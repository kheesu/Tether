package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"connectrpc.com/connect/v2"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

var viewerSeq atomic.Uint64

// tab is owned exclusively by Manager's actor goroutine (no locks).
type tab struct {
	name           string
	workspace      string
	targetID       string
	sessionID      string
	url            string
	title          string
	width          uint32
	height         uint32
	dpr            float32
	viewportLocked bool
	mobile         bool
	canGoBack      bool
	canGoForward   bool
	loading        bool
	screencasting  bool
	frameSeq       uint32
	lastFrame      *nodev1.BrowserFrame
	activeViewerID uint64
	viewers        map[uint64]*Viewer
}

func (t *tab) proto() *nodev1.BrowserTab {
	return &nodev1.BrowserTab{
		Name:           t.name,
		Workspace:      t.workspace,
		Url:            t.url,
		Title:          t.title,
		Width:          t.width,
		Height:         t.height,
		ViewportLocked: t.viewportLocked,
		CanGoBack:      t.canGoBack,
		CanGoForward:   t.canGoForward,
		Loading:        t.loading,
		Dpr:            t.dpr,
	}
}

type navHistory struct {
	CurrentIndex int `json:"currentIndex"`
	Entries      []struct {
		ID    int    `json:"id"`
		URL   string `json:"url"`
		Title string `json:"title"`
	} `json:"entries"`
}

type jsRect struct {
	X      float32 `json:"x"`
	Y      float32 `json:"y"`
	Width  float32 `json:"width"`
	Height float32 `json:"height"`
}

type jsHitResult struct {
	Rect      jsRect `json:"rect"`
	Tag       string `json:"tag"`
	Text      string `json:"text"`
	Selector  string `json:"selector"`
	Component string `json:"component"`
	Source    string `json:"source"`
}

type jsRegionResult struct {
	Rect             jsRect `json:"rect"`
	AncestorSelector string `json:"ancestorSelector"`
	Items            []struct {
		Tag       string `json:"tag"`
		Text      string `json:"text"`
		Selector  string `json:"selector"`
		Component string `json:"component"`
		Source    string `json:"source"`
	} `json:"items"`
}

func evalJSON(ctx context.Context, cdp *cdpClient, sid, expr string, out any) error {
	var res struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text string `json:"text"`
		} `json:"exceptionDetails"`
	}
	if err := cdp.Call(ctx, sid, "Runtime.evaluate", map[string]any{
		"expression":    expr,
		"returnByValue": true,
	}, &res); err != nil {
		return err
	}
	if res.ExceptionDetails != nil {
		return fmt.Errorf("page evaluation failed: %s", res.ExceptionDetails.Text)
	}
	if len(res.Result.Value) == 0 || string(res.Result.Value) == "null" {
		return nil
	}
	return json.Unmarshal(res.Result.Value, out)
}

// Viewer is one client attached to a browser tab. Its outbound frame queue
// enforces at most 2 frames in flight while dropping intermediate frames;
// inbound input coalescing runs inside AttachTab's own goroutine.
type Viewer struct {
	id      uint64
	mgr     *Manager
	tabName string

	mu           sync.Mutex
	closed       bool
	inFlight     int
	pendingFrame *nodev1.BrowserFrame
	queue        []*nodev1.AttachTabResponse
	notify       chan struct{}
}

func newViewer(mgr *Manager, tabName string) *Viewer {
	return &Viewer{
		id:      viewerSeq.Add(1),
		mgr:     mgr,
		tabName: tabName,
		notify:  make(chan struct{}, 1),
	}
}

func (v *Viewer) signal() {
	select {
	case v.notify <- struct{}{}:
	default:
	}
}

func (v *Viewer) enqueue(res *nodev1.AttachTabResponse) {
	v.mu.Lock()
	if !v.closed {
		v.queue = append(v.queue, res)
		v.signal()
	}
	v.mu.Unlock()
}

func (v *Viewer) offerFrame(frame *nodev1.BrowserFrame) {
	v.mu.Lock()
	if !v.closed {
		v.pendingFrame = frame
		if v.inFlight < maxFramesInFlight {
			v.signal()
		}
	}
	v.mu.Unlock()
}

// Next blocks until the next outbound response is ready or the viewer/ctx ends.
func (v *Viewer) Next(ctx context.Context) (*nodev1.AttachTabResponse, bool) {
	for {
		v.mu.Lock()
		if len(v.queue) > 0 {
			res := v.queue[0]
			v.queue = v.queue[1:]
			v.mu.Unlock()
			return res, true
		}
		if v.pendingFrame != nil && v.inFlight < maxFramesInFlight {
			frame := v.pendingFrame
			v.pendingFrame = nil
			v.inFlight++
			v.mu.Unlock()
			return &nodev1.AttachTabResponse{Kind: &nodev1.AttachTabResponse_Frame{Frame: frame}}, true
		}
		if v.closed {
			v.mu.Unlock()
			return nil, false
		}
		v.mu.Unlock()

		select {
		case <-v.notify:
		case <-ctx.Done():
			return nil, false
		}
	}
}

// RunInput consumes inbound requests for this viewer, coalescing consecutive
// mouse moves and wheel deltas locally and returning on the first error.
func (v *Viewer) RunInput(ctx context.Context, incoming <-chan *nodev1.AttachTabRequest) error {
	var pendingMove *nodev1.BrowserMouseInput
	var pendingWheel *nodev1.BrowserMouseInput
	var timer *time.Timer
	var flushC <-chan time.Time

	armFlush := func() {
		if timer == nil {
			timer = time.NewTimer(inputCoalesceInterval)
			flushC = timer.C
		}
	}
	flush := func() error {
		if timer != nil {
			timer.Stop()
			timer = nil
			flushC = nil
		}
		if pendingMove != nil {
			in := pendingMove
			pendingMove = nil
			if err := v.sendMouse(ctx, in); err != nil {
				return err
			}
		}
		if pendingWheel != nil {
			in := pendingWheel
			pendingWheel = nil
			if err := v.sendMouse(ctx, in); err != nil {
				return err
			}
		}
		return nil
	}
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-flushC:
			if err := flush(); err != nil {
				return err
			}
		case req, ok := <-incoming:
			if !ok {
				return nil
			}
			if m := req.GetMouse(); m != nil {
				if m.Kind == nodev1.BrowserMouseKind_BROWSER_MOUSE_KIND_MOVE {
					pendingMove = m
					armFlush()
					continue
				}
				if m.Kind == nodev1.BrowserMouseKind_BROWSER_MOUSE_KIND_WHEEL {
					if pendingWheel == nil {
						pendingWheel = &nodev1.BrowserMouseInput{
							Kind:      nodev1.BrowserMouseKind_BROWSER_MOUSE_KIND_WHEEL,
							X:         m.X,
							Y:         m.Y,
							Dx:        m.Dx,
							Dy:        m.Dy,
							Modifiers: m.Modifiers,
						}
					} else {
						pendingWheel.X = m.X
						pendingWheel.Y = m.Y
						pendingWheel.Dx += m.Dx
						pendingWheel.Dy += m.Dy
						pendingWheel.Modifiers = m.Modifiers
					}
					armFlush()
					continue
				}
			}
			if err := flush(); err != nil {
				return err
			}
			if err := v.handleImmediate(ctx, req); err != nil {
				return err
			}
		}
	}
}

func (v *Viewer) handleImmediate(ctx context.Context, req *nodev1.AttachTabRequest) error {
	switch kind := req.Kind.(type) {
	case *nodev1.AttachTabRequest_FrameAck:
		v.mu.Lock()
		if v.inFlight > 0 {
			v.inFlight--
		}
		if v.pendingFrame != nil && v.inFlight < maxFramesInFlight {
			v.signal()
		}
		v.mu.Unlock()
		return nil
	case *nodev1.AttachTabRequest_Viewport:
		return v.setViewport(ctx, kind.Viewport)
	case *nodev1.AttachTabRequest_Nav:
		return v.navigate(ctx, kind.Nav)
	case *nodev1.AttachTabRequest_Mouse:
		return v.sendMouse(ctx, kind.Mouse)
	case *nodev1.AttachTabRequest_Key:
		return v.sendKey(ctx, kind.Key)
	case *nodev1.AttachTabRequest_InsertText:
		return v.insertText(ctx, kind.InsertText)
	case *nodev1.AttachTabRequest_HitTest:
		return v.hitTest(ctx, kind.HitTest.X, kind.HitTest.Y)
	}
	return nil
}

func (v *Viewer) session(ctx context.Context, claimInput bool) (*cdpClient, string, error) {
	var cdp *cdpClient
	var sid string
	err := v.mgr.do(ctx, func() error {
		t, ok := v.mgr.tabs[v.tabName]
		if !ok {
			return connect.Errorf(connect.CodeNotFound, l10n.T("Tab not found: %s"), v.tabName)
		}
		if v.mgr.cdp == nil || t.sessionID == "" {
			return connect.NewError(connect.CodeUnavailable, l10n.T("The browser session isn't connected"))
		}
		if claimInput && !t.viewportLocked {
			t.activeViewerID = v.id
		}
		cdp = v.mgr.cdp
		sid = t.sessionID
		return nil
	})
	return cdp, sid, err
}

func (v *Viewer) setViewport(ctx context.Context, vp *nodev1.BrowserViewport) error {
	if vp.Width == 0 || vp.Height == 0 {
		return nil
	}
	w := min(max(vp.Width, 200), 3840)
	h := min(max(vp.Height, 200), 3840)
	dpr := vp.Dpr
	if dpr <= 0 {
		dpr = 1
	}

	var cdp *cdpClient
	var sid string
	var shouldApply bool
	if err := v.mgr.do(ctx, func() error {
		t, ok := v.mgr.tabs[v.tabName]
		if !ok {
			return connect.Errorf(connect.CodeNotFound, l10n.T("Tab not found: %s"), v.tabName)
		}
		if v.mgr.cdp == nil || t.sessionID == "" {
			return connect.NewError(connect.CodeUnavailable, l10n.T("The browser session isn't connected"))
		}
		if t.viewportLocked && !vp.Locked {
			t.viewportLocked = false
			t.activeViewerID = v.id
		} else if vp.Locked {
			t.viewportLocked = true
		} else if t.activeViewerID != 0 && t.activeViewerID != v.id {
			return nil
		}
		if t.width == w && t.height == h && t.dpr == dpr && t.mobile == vp.Mobile && t.viewportLocked == vp.Locked {
			return nil
		}
		t.width, t.height, t.dpr, t.mobile = w, h, dpr, vp.Mobile
		cdp, sid = v.mgr.cdp, t.sessionID
		shouldApply = true
		v.mgr.broadcastTabState(t)
		return nil
	}); err != nil {
		return err
	}
	if !shouldApply {
		return nil
	}
	return applyMetrics(ctx, cdp, sid, w, h, dpr, vp.Mobile)
}

func (v *Viewer) navigate(ctx context.Context, nav *nodev1.BrowserNavAction) error {
	cdp, sid, err := v.session(ctx, true)
	if err != nil {
		return err
	}
	switch nav.Kind {
	case nodev1.BrowserNavKind_BROWSER_NAV_KIND_GOTO:
		url := strings.TrimSpace(nav.Url)
		if url == "" {
			return nil
		}
		return cdp.Call(ctx, sid, "Page.navigate", map[string]any{"url": url}, nil)
	case nodev1.BrowserNavKind_BROWSER_NAV_KIND_RELOAD:
		return cdp.Call(ctx, sid, "Page.reload", nil, nil)
	case nodev1.BrowserNavKind_BROWSER_NAV_KIND_BACK, nodev1.BrowserNavKind_BROWSER_NAV_KIND_FORWARD:
		var hist navHistory
		if err := cdp.Call(ctx, sid, "Page.getNavigationHistory", nil, &hist); err != nil {
			return err
		}
		idx := hist.CurrentIndex - 1
		if nav.Kind == nodev1.BrowserNavKind_BROWSER_NAV_KIND_FORWARD {
			idx = hist.CurrentIndex + 1
		}
		if idx < 0 || idx >= len(hist.Entries) {
			return nil
		}
		return cdp.Call(ctx, sid, "Page.navigateToHistoryEntry", map[string]any{"entryId": hist.Entries[idx].ID}, nil)
	}
	return nil
}

func (v *Viewer) sendMouse(ctx context.Context, in *nodev1.BrowserMouseInput) error {
	cdp, sid, err := v.session(ctx, true)
	if err != nil {
		return err
	}
	params := map[string]any{
		"x":         float64(in.X),
		"y":         float64(in.Y),
		"modifiers": in.Modifiers,
	}
	switch in.Kind {
	case nodev1.BrowserMouseKind_BROWSER_MOUSE_KIND_MOVE:
		params["type"] = "mouseMoved"
		params["button"] = "none"
	case nodev1.BrowserMouseKind_BROWSER_MOUSE_KIND_DOWN:
		params["type"] = "mousePressed"
		params["button"] = mouseButtonName(in.Button)
		params["buttons"] = mouseButtonMask(in.Button)
		clicks := in.Clicks
		if clicks == 0 {
			clicks = 1
		}
		params["clickCount"] = clicks
	case nodev1.BrowserMouseKind_BROWSER_MOUSE_KIND_UP:
		params["type"] = "mouseReleased"
		params["button"] = mouseButtonName(in.Button)
		clicks := in.Clicks
		if clicks == 0 {
			clicks = 1
		}
		params["clickCount"] = clicks
	case nodev1.BrowserMouseKind_BROWSER_MOUSE_KIND_WHEEL:
		params["type"] = "mouseWheel"
		params["deltaX"] = float64(in.Dx)
		params["deltaY"] = float64(in.Dy)
	default:
		return nil
	}
	return cdp.Call(ctx, sid, "Input.dispatchMouseEvent", params, nil)
}

func (v *Viewer) sendKey(ctx context.Context, in *nodev1.BrowserKeyInput) error {
	cdp, sid, err := v.session(ctx, true)
	if err != nil {
		return err
	}
	typ := "rawKeyDown"
	if in.Kind == nodev1.BrowserKeyKind_BROWSER_KEY_KIND_UP {
		typ = "keyUp"
	}
	params := map[string]any{
		"type":                  typ,
		"key":                   in.Key,
		"code":                  in.Code,
		"modifiers":             in.Modifiers,
		"windowsVirtualKeyCode": in.KeyCode,
		"nativeVirtualKeyCode":  in.KeyCode,
	}
	if in.Kind == nodev1.BrowserKeyKind_BROWSER_KEY_KIND_DOWN && in.Key == "Enter" {
		params["type"] = "keyDown"
		params["text"] = "\r"
		params["unmodifiedText"] = "\r"
	}
	return cdp.Call(ctx, sid, "Input.dispatchKeyEvent", params, nil)
}

func (v *Viewer) insertText(ctx context.Context, text string) error {
	if text == "" {
		return nil
	}
	cdp, sid, err := v.session(ctx, true)
	if err != nil {
		return err
	}
	return cdp.Call(ctx, sid, "Input.insertText", map[string]any{"text": text}, nil)
}

func (v *Viewer) hitTest(ctx context.Context, x, y float32) error {
	cdp, sid, err := v.session(ctx, false)
	if err != nil {
		return err
	}
	if err := cdp.Call(ctx, sid, "Runtime.evaluate", map[string]any{"expression": annotateScript}, nil); err != nil {
		return err
	}
	var hit jsHitResult
	expr := fmt.Sprintf("window.__trizanoAnnotate.hit(%v, %v)", x, y)
	if err := evalJSON(ctx, cdp, sid, expr, &hit); err != nil {
		return err
	}
	res := &nodev1.BrowserHitResult{}
	if hit.Tag != "" {
		label := "<" + hit.Tag + ">"
		if hit.Component != "" {
			label = fmt.Sprintf("<%s> (%s)", hit.Tag, hit.Component)
		}
		res = &nodev1.BrowserHitResult{
			Rect:      &nodev1.BrowserRect{X: hit.Rect.X, Y: hit.Rect.Y, Width: hit.Rect.Width, Height: hit.Rect.Height},
			Label:     sanitizeUTF8(label),
			Tag:       sanitizeUTF8(hit.Tag),
			Selector:  sanitizeUTF8(hit.Selector),
			Component: sanitizeUTF8(hit.Component),
			Source:    sanitizeUTF8(hit.Source),
		}
	}
	v.enqueue(&nodev1.AttachTabResponse{Kind: &nodev1.AttachTabResponse_Hit{Hit: res}})
	return nil
}

// Close detaches the viewer from its tab.
func (v *Viewer) Close() {
	v.mgr.detachViewer(v)
	v.close()
}

func (v *Viewer) close() {
	v.mu.Lock()
	if !v.closed {
		v.closed = true
		v.signal()
	}
	v.mu.Unlock()
}

func mouseButtonName(btn uint32) string {
	switch btn {
	case 1:
		return "middle"
	case 2:
		return "right"
	default:
		return "left"
	}
}

func mouseButtonMask(btn uint32) uint32 {
	switch btn {
	case 1:
		return 4
	case 2:
		return 2
	default:
		return 1
	}
}
