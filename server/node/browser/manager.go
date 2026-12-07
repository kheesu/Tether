package browser

import (
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"google.golang.org/protobuf/proto"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"
	"github.com/1molchuan/trizano/server/internal/ids"
	"github.com/1molchuan/trizano/server/node/files"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

//go:embed annotate.js
var annotateScript string

// AnnotateScript returns the embedded in-page element/region inspection script
// shared by CDP streaming and desktop port-forwarded previews.
func AnnotateScript() string { return annotateScript }

const (
	defaultWidth            = 1280
	defaultHeight           = 800
	defaultDPR              = float32(1)
	maxFramesInFlight       = 2
	maxScreenshotSide       = 1024.0
	emptyChromeIdleDuration = 60 * time.Second
	noViewerIdleDuration    = 10 * time.Minute
	inputCoalesceInterval   = 16 * time.Millisecond
)

var errClosed = connect.NewError(connect.CodeUnavailable, l10n.T("The node's browser is closed"))

type command struct {
	f    func() error
	done chan error
}

type cdpEventMsg struct {
	cdp       *cdpClient
	sessionID string
	method    string
	params    json.RawMessage
}

// Manager owns the node's headless Chromium instance and all browser tabs.
// All mutable fields after closeOnce belong exclusively to the run goroutine;
// callers interact via do.
type Manager struct {
	profileDir  string
	attachments *files.Attachments
	publish     func(*nodev1.Event)

	cmds      chan command
	cdpEvents chan cdpEventMsg
	cdpClosed chan *chromeProcess
	quit      chan struct{}
	stopped   chan struct{}
	closeOnce sync.Once

	proc         *chromeProcess
	cdp          *cdpClient
	launching    chan struct{}
	tabs         map[string]*tab
	order        []string
	bySession    map[string]*tab
	byTarget     map[string]*tab
	totalViewers int
	emptyTimer   *time.Timer
	emptyCh      <-chan time.Time
	idleTimer    *time.Timer
	idleCh       <-chan time.Time
}

// NewManager starts the single-owner browser actor whose Chromium profile lives
// at profileDir.
func NewManager(profileDir string, attachments *files.Attachments, publish func(*nodev1.Event)) *Manager {
	m := &Manager{
		profileDir:  profileDir,
		attachments: attachments,
		publish:     publish,
		cmds:        make(chan command),
		cdpEvents:   make(chan cdpEventMsg, 64),
		cdpClosed:   make(chan *chromeProcess, 4),
		quit:        make(chan struct{}),
		stopped:     make(chan struct{}),
		tabs:        make(map[string]*tab),
		bySession:   make(map[string]*tab),
		byTarget:    make(map[string]*tab),
	}
	go m.run()
	return m
}

func (m *Manager) do(ctx context.Context, f func() error) error {
	c := command{f: f, done: make(chan error, 1)}
	select {
	case m.cmds <- c:
	case <-m.stopped:
		return errClosed
	case <-ctx.Done():
		return ctx.Err()
	}
	select {
	case err := <-c.done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (m *Manager) run() {
	defer close(m.stopped)
	for {
		select {
		case c := <-m.cmds:
			c.done <- c.f()
		case ev := <-m.cdpEvents:
			if ev.cdp == m.cdp {
				m.handleCDPEvent(ev.sessionID, ev.method, ev.params)
			}
		case proc := <-m.cdpClosed:
			if m.proc == proc {
				m.detachChrome()
			}
		case <-m.emptyCh:
			m.emptyTimer = nil
			m.emptyCh = nil
			if len(m.tabs) == 0 && m.proc != nil {
				m.shutdownChrome()
			}
		case <-m.idleCh:
			m.idleTimer = nil
			m.idleCh = nil
			if m.totalViewers == 0 && m.proc != nil {
				m.shutdownChrome()
			}
		case <-m.quit:
			m.stopTimers()
			for _, t := range m.tabs {
				for _, v := range t.viewers {
					v.close()
				}
				t.viewers = nil
			}
			m.totalViewers = 0
			m.shutdownChrome()
			return
		}
	}
}

func (m *Manager) stopEmptyTimer() {
	if m.emptyTimer != nil {
		m.emptyTimer.Stop()
		m.emptyTimer = nil
		m.emptyCh = nil
	}
}

func (m *Manager) stopIdleTimer() {
	if m.idleTimer != nil {
		m.idleTimer.Stop()
		m.idleTimer = nil
		m.idleCh = nil
	}
}

func (m *Manager) stopTimers() {
	m.stopEmptyTimer()
	m.stopIdleTimer()
}

func (m *Manager) resetEmptyTimer() {
	m.stopEmptyTimer()
	m.emptyTimer = time.NewTimer(emptyChromeIdleDuration)
	m.emptyCh = m.emptyTimer.C
}

func (m *Manager) resetIdleTimer() {
	m.stopIdleTimer()
	m.idleTimer = time.NewTimer(noViewerIdleDuration)
	m.idleCh = m.idleTimer.C
}

// detachChrome clears Chromium references after an unexpected CDP close.
func (m *Manager) detachChrome() {
	m.proc = nil
	m.cdp = nil
	m.bySession = make(map[string]*tab)
	m.byTarget = make(map[string]*tab)
	for _, t := range m.tabs {
		t.targetID = ""
		t.sessionID = ""
		t.screencasting = false
		for _, v := range t.viewers {
			v.close()
		}
		t.viewers = make(map[uint64]*Viewer)
		t.activeViewerID = 0
	}
	m.totalViewers = 0
	m.stopTimers()
}

// shutdownChrome closes the active Chromium process and hibernates open tabs.
func (m *Manager) shutdownChrome() {
	proc, cdp := m.proc, m.cdp
	m.proc = nil
	m.cdp = nil
	m.bySession = make(map[string]*tab)
	m.byTarget = make(map[string]*tab)
	for _, t := range m.tabs {
		t.targetID = ""
		t.sessionID = ""
		t.screencasting = false
	}
	m.stopTimers()
	if cdp != nil {
		cdp.Close()
	}
	if proc != nil {
		proc.Close()
	}
}

// Close shuts down Chromium and stops the actor goroutine.
func (m *Manager) Close() {
	m.closeOnce.Do(func() {
		close(m.quit)
		<-m.stopped
	})
}

// PIDs returns the PIDs of managed Chromium processes so PortService can exclude them.
func (m *Manager) PIDs() []int {
	var pids []int
	_ = m.do(context.Background(), func() error {
		if m.proc != nil {
			pids = []int{m.proc.pid}
		}
		return nil
	})
	return pids
}

// List returns all current tabs in creation order.
func (m *Manager) List() []*nodev1.BrowserTab {
	var out []*nodev1.BrowserTab
	_ = m.do(context.Background(), func() error {
		out = make([]*nodev1.BrowserTab, 0, len(m.order))
		for _, name := range m.order {
			out = append(out, m.tabs[name].proto())
		}
		return nil
	})
	return out
}

func (m *Manager) ensureChrome(ctx context.Context) (*cdpClient, error) {
	for {
		var cdp *cdpClient
		var wait chan struct{}
		var weLaunch bool
		err := m.do(ctx, func() error {
			if m.cdp != nil {
				cdp = m.cdp
				return nil
			}
			if m.launching != nil {
				wait = m.launching
				return nil
			}
			m.launching = make(chan struct{})
			weLaunch = true
			return nil
		})
		if err != nil {
			return nil, err
		}
		if cdp != nil {
			return cdp, nil
		}
		if !weLaunch {
			select {
			case <-wait:
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}

		proc, client, launchErr := m.startChrome(ctx)
		storeErr := m.do(context.Background(), func() error {
			ch := m.launching
			m.launching = nil
			if launchErr == nil {
				m.proc = proc
				m.cdp = client
			}
			close(ch)
			return nil
		})
		if launchErr != nil {
			return nil, launchErr
		}
		if storeErr != nil {
			// Manager closed while Chrome was launching; best-effort cleanup.
			client.Close()
			proc.Close()
			return nil, storeErr
		}
		return client, nil
	}
}

func (m *Manager) startChrome(ctx context.Context) (*chromeProcess, *cdpClient, error) {
	bin, err := detectBinary()
	if err != nil {
		return nil, nil, err
	}
	proc, err := launchChrome(ctx, bin, m.profileDir)
	if err != nil {
		return nil, nil, connect.Errorf(connect.CodeInternal, l10n.T("Couldn't start the browser: %v"), err)
	}
	var cdp *cdpClient
	cdp, err = dialCDP(
		ctx,
		proc.wsURL,
		func(sessionID, method string, params json.RawMessage) {
			select {
			case m.cdpEvents <- cdpEventMsg{cdp: cdp, sessionID: sessionID, method: method, params: params}:
			case <-m.stopped:
			}
		},
		func(_ error) {
			select {
			case m.cdpClosed <- proc:
			case <-m.stopped:
			}
		},
	)
	if err != nil {
		proc.Close()
		return nil, nil, connect.Errorf(connect.CodeInternal, l10n.T("Couldn't connect to the browser's CDP: %v"), err)
	}
	if err := cdp.Call(ctx, "", "Target.setDiscoverTargets", map[string]any{"discover": true}, nil); err != nil {
		cdp.Close()
		proc.Close()
		return nil, nil, connect.Errorf(connect.CodeInternal, l10n.T("Couldn't initialize the browser's CDP: %v"), err)
	}
	return proc, cdp, nil
}

// CreateTab launches Chromium on demand, opens a tab at url, and returns it.
func (m *Manager) CreateTab(ctx context.Context, req *nodev1.CreateTabRequest) (*nodev1.BrowserTab, error) {
	cdp, err := m.ensureChrome(ctx)
	if err != nil {
		return nil, err
	}

	targetURL := strings.TrimSpace(req.Url)
	if targetURL == "" {
		targetURL = "about:blank"
	}
	width := req.Width
	if width == 0 {
		width = defaultWidth
	}
	height := req.Height
	if height == 0 {
		height = defaultHeight
	}

	var created struct {
		TargetID string `json:"targetId"`
	}
	if err := cdp.Call(ctx, "", "Target.createTarget", map[string]any{"url": targetURL}, &created); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
	}

	sessionID, err := bindTarget(ctx, cdp, created.TargetID, width, height, defaultDPR, false)
	if err != nil {
		// Best-effort cleanup of the newly created target on bind failure.
		_ = cdp.Call(cdp.ctx, "", "Target.closeTarget", map[string]any{"targetId": created.TargetID}, nil)
		return nil, err
	}

	t := &tab{
		name:      ids.Name("tabs", ids.New()),
		workspace: req.Workspace,
		targetID:  created.TargetID,
		sessionID: sessionID,
		url:       targetURL,
		width:     width,
		height:    height,
		dpr:       defaultDPR,
		viewers:   make(map[uint64]*Viewer),
	}

	var pb *nodev1.BrowserTab
	if err := m.do(ctx, func() error {
		m.tabs[t.name] = t
		m.order = append(m.order, t.name)
		m.bySession[sessionID] = t
		m.byTarget[created.TargetID] = t
		m.stopEmptyTimer()
		if m.totalViewers == 0 {
			m.resetIdleTimer()
		}
		pb = t.proto()
		m.publish(&nodev1.Event{Kind: &nodev1.Event_BrowserTab{BrowserTab: &nodev1.BrowserTabChanged{Tab: cloneTab(pb)}}})
		return nil
	}); err != nil {
		// Best-effort cleanup if the caller canceled or manager closed before registration.
		_ = cdp.Call(cdp.ctx, "", "Target.closeTarget", map[string]any{"targetId": created.TargetID}, nil)
		return nil, err
	}

	go m.refreshNavHistory(cdp, sessionID)
	return pb, nil
}

// CloseTab closes a tab and schedules Chromium shutdown when no tabs remain.
func (m *Manager) CloseTab(ctx context.Context, name string) error {
	if _, ok := ids.ID("tabs", name); !ok {
		return connect.Errorf(connect.CodeInvalidArgument, l10n.T("Invalid tab name: %q"), name)
	}
	var cdp *cdpClient
	var targetID string
	if err := m.do(ctx, func() error {
		t, ok := m.tabs[name]
		if !ok {
			return connect.Errorf(connect.CodeNotFound, l10n.T("Tab not found: %s"), name)
		}
		cdp = m.cdp
		targetID = t.targetID
		m.removeTab(t)
		return nil
	}); err != nil {
		return err
	}
	if cdp != nil && targetID != "" {
		if err := cdp.Call(ctx, "", "Target.closeTarget", map[string]any{"targetId": targetID}, nil); err != nil {
			return connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
		}
	}
	return nil
}

func (m *Manager) removeTab(t *tab) {
	delete(m.tabs, t.name)
	m.order = slices.DeleteFunc(m.order, func(n string) bool { return n == t.name })
	if t.sessionID != "" {
		delete(m.bySession, t.sessionID)
	}
	if t.targetID != "" {
		delete(m.byTarget, t.targetID)
	}
	for _, v := range t.viewers {
		v.close()
	}
	m.totalViewers -= len(t.viewers)
	if m.totalViewers < 0 {
		m.totalViewers = 0
	}
	t.viewers = nil
	t.targetID = ""
	t.sessionID = ""
	t.screencasting = false
	if len(m.tabs) == 0 && m.proc != nil {
		m.stopIdleTimer()
		m.resetEmptyTimer()
	}
	m.publish(&nodev1.Event{Kind: &nodev1.Event_BrowserTabRemoved{BrowserTabRemoved: &nodev1.BrowserTabRemoved{Name: t.name}}})
}

func (m *Manager) ensureTabAwake(ctx context.Context, name string) (*cdpClient, string, error) {
	if _, ok := ids.ID("tabs", name); !ok {
		return nil, "", connect.Errorf(connect.CodeInvalidArgument, l10n.T("Invalid tab name: %q"), name)
	}
	var cdp *cdpClient
	var sid, savedURL string
	var w, h uint32
	var dpr float32
	var mobile bool
	if err := m.do(ctx, func() error {
		t, ok := m.tabs[name]
		if !ok {
			return connect.Errorf(connect.CodeNotFound, l10n.T("Tab not found: %s"), name)
		}
		if m.cdp != nil && t.sessionID != "" {
			cdp = m.cdp
			sid = t.sessionID
			return nil
		}
		savedURL = t.url
		if savedURL == "" {
			savedURL = "about:blank"
		}
		w, h, dpr, mobile = t.width, t.height, t.dpr, t.mobile
		return nil
	}); err != nil {
		return nil, "", err
	}
	if cdp != nil && sid != "" {
		return cdp, sid, nil
	}

	cdp, err := m.ensureChrome(ctx)
	if err != nil {
		return nil, "", err
	}

	var created struct {
		TargetID string `json:"targetId"`
	}
	if err := cdp.Call(ctx, "", "Target.createTarget", map[string]any{"url": savedURL}, &created); err != nil {
		return nil, "", connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
	}
	newSID, err := bindTarget(ctx, cdp, created.TargetID, w, h, dpr, mobile)
	if err != nil {
		// Best-effort cleanup of the newly created target on bind failure.
		_ = cdp.Call(cdp.ctx, "", "Target.closeTarget", map[string]any{"targetId": created.TargetID}, nil)
		return nil, "", err
	}

	var duplicate bool
	if err := m.do(ctx, func() error {
		t, ok := m.tabs[name]
		if !ok {
			duplicate = true
			return connect.Errorf(connect.CodeNotFound, l10n.T("Tab not found: %s"), name)
		}
		if t.sessionID != "" {
			duplicate = true
			sid = t.sessionID
			return nil
		}
		t.targetID = created.TargetID
		t.sessionID = newSID
		m.bySession[newSID] = t
		m.byTarget[created.TargetID] = t
		sid = newSID
		return nil
	}); err != nil {
		// Best-effort cleanup of the target when waking was canceled or tab closed.
		_ = cdp.Call(cdp.ctx, "", "Target.closeTarget", map[string]any{"targetId": created.TargetID}, nil)
		return nil, "", err
	}
	if duplicate {
		// Another concurrent wake beat us; best-effort close of the extra target.
		_ = cdp.Call(cdp.ctx, "", "Target.closeTarget", map[string]any{"targetId": created.TargetID}, nil)
	} else {
		go m.refreshNavHistory(cdp, sid)
	}
	return cdp, sid, nil
}

// Attach connects a viewer to a tab, waking Chromium if hibernated.
func (m *Manager) Attach(ctx context.Context, name string) (*Viewer, error) {
	cdp, sid, err := m.ensureTabAwake(ctx, name)
	if err != nil {
		return nil, err
	}

	v := newViewer(m, name)
	var startCast bool
	var state *nodev1.BrowserTab
	var lastFrame *nodev1.BrowserFrame
	if err := m.do(ctx, func() error {
		t, ok := m.tabs[name]
		if !ok {
			return connect.Errorf(connect.CodeNotFound, l10n.T("Tab not found: %s"), name)
		}
		t.viewers[v.id] = v
		if t.activeViewerID == 0 {
			t.activeViewerID = v.id
		}
		m.totalViewers++
		m.stopIdleTimer()
		if !t.screencasting {
			t.screencasting = true
			startCast = true
		}
		state = t.proto()
		lastFrame = t.lastFrame
		return nil
	}); err != nil {
		return nil, err
	}

	v.enqueue(&nodev1.AttachTabResponse{Kind: &nodev1.AttachTabResponse_State{State: state}})
	if startCast {
		if err := cdp.Call(ctx, sid, "Page.startScreencast", map[string]any{
			"format":        "jpeg",
			"quality":       80,
			"everyNthFrame": 1,
		}, nil); err != nil {
			v.Close()
			return nil, connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
		}
	} else if lastFrame != nil {
		v.offerFrame(lastFrame)
	}
	return v, nil
}

func (m *Manager) detachViewer(v *Viewer) {
	var cdp *cdpClient
	var sid string
	_ = m.do(context.Background(), func() error {
		t, ok := m.tabs[v.tabName]
		if !ok {
			return nil
		}
		if _, present := t.viewers[v.id]; !present {
			return nil
		}
		delete(t.viewers, v.id)
		if t.activeViewerID == v.id {
			t.activeViewerID = 0
			for id := range t.viewers {
				t.activeViewerID = id
				break
			}
		}
		if m.totalViewers > 0 {
			m.totalViewers--
		}
		if len(t.viewers) == 0 && t.screencasting {
			t.screencasting = false
			cdp = m.cdp
			sid = t.sessionID
		}
		if m.totalViewers == 0 && len(m.tabs) > 0 && m.proc != nil {
			m.resetIdleTimer()
		}
		return nil
	})
	if cdp != nil && sid != "" {
		// Best-effort stop when the last viewer leaves; Chrome may already be closing.
		_ = cdp.Call(cdp.ctx, sid, "Page.stopScreencast", nil, nil)
	}
}

// CaptureAnnotation evaluates hit() or region() on the tab and optionally
// captures a cropped PNG screenshot stored as a node attachment.
func (m *Manager) CaptureAnnotation(ctx context.Context, req *nodev1.CaptureAnnotationRequest) (*nodev1.CaptureAnnotationResponse, error) {
	if req.Rect == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, l10n.T("Annotation coordinates missing"))
	}
	cdp, sid, err := m.ensureTabAwake(ctx, req.Tab)
	if err != nil {
		return nil, err
	}
	var tabURL string
	var vw, vh uint32
	var dpr float32
	if err := m.do(ctx, func() error {
		t, ok := m.tabs[req.Tab]
		if !ok {
			return connect.Errorf(connect.CodeNotFound, l10n.T("Tab not found: %s"), req.Tab)
		}
		tabURL, vw, vh, dpr = t.url, t.width, t.height, t.dpr
		return nil
	}); err != nil {
		return nil, err
	}

	if err := cdp.Call(ctx, sid, "Runtime.evaluate", map[string]any{"expression": annotateScript}, nil); err != nil {
		return nil, connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
	}

	out := &nodev1.CaptureAnnotationResponse{
		Url:            tabURL,
		ViewportWidth:  vw,
		ViewportHeight: vh,
		Dpr:            dpr,
	}

	var clipRect *nodev1.BrowserRect
	var pad float64
	if req.Rect.Width <= 0 || req.Rect.Height <= 0 {
		var hit jsHitResult
		expr := fmt.Sprintf("window.__trizanoAnnotate.hit(%v, %v)", req.Rect.X, req.Rect.Y)
		if err := evalJSON(ctx, cdp, sid, expr, &hit); err != nil {
			return nil, connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
		}
		if hit.Tag == "" {
			return nil, connect.NewError(connect.CodeNotFound, l10n.T("No annotatable page element at that position"))
		}
		out.Bounds = &nodev1.BrowserRect{X: hit.Rect.X, Y: hit.Rect.Y, Width: hit.Rect.Width, Height: hit.Rect.Height}
		out.Element = &nodev1.AnnotatedElement{
			Tag:       sanitizeUTF8(hit.Tag),
			Text:      sanitizeUTF8(hit.Text),
			Selector:  sanitizeUTF8(hit.Selector),
			Component: sanitizeUTF8(hit.Component),
			Source:    sanitizeUTF8(hit.Source),
		}
		clipRect = out.Bounds
		pad = 8
	} else {
		var reg jsRegionResult
		expr := fmt.Sprintf("window.__trizanoAnnotate.region({x:%v,y:%v,width:%v,height:%v})", req.Rect.X, req.Rect.Y, req.Rect.Width, req.Rect.Height)
		if err := evalJSON(ctx, cdp, sid, expr, &reg); err != nil {
			return nil, connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
		}
		out.Bounds = &nodev1.BrowserRect{X: req.Rect.X, Y: req.Rect.Y, Width: req.Rect.Width, Height: req.Rect.Height}
		out.AncestorSelector = sanitizeUTF8(reg.AncestorSelector)
		for _, item := range reg.Items {
			out.Items = append(out.Items, &nodev1.AnnotatedElement{
				Tag:       sanitizeUTF8(item.Tag),
				Text:      sanitizeUTF8(item.Text),
				Selector:  sanitizeUTF8(item.Selector),
				Component: sanitizeUTF8(item.Component),
				Source:    sanitizeUTF8(item.Source),
			})
		}
		clipRect = out.Bounds
	}

	if req.WithScreenshot && clipRect != nil {
		cx, cy, cw, ch, scale := clampScreenshotClip(clipRect, vw, vh, dpr, pad)
		var shot struct {
			Data string `json:"data"`
		}
		if err := cdp.Call(ctx, sid, "Page.captureScreenshot", map[string]any{
			"format": "png",
			"clip": map[string]any{
				"x":      cx,
				"y":      cy,
				"width":  cw,
				"height": ch,
				"scale":  scale,
			},
		}, &shot); err != nil {
			return nil, connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
		}
		raw, err := base64.StdEncoding.DecodeString(shot.Data)
		if err != nil {
			return nil, connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
		}
		att, err := m.attachments.Save("annotation.png", raw)
		if err != nil {
			return nil, err
		}
		out.Screenshot = &nodev1.Attachment{
			Id:       att.ID,
			Name:     att.Name,
			MimeType: att.MimeType,
			Size:     att.Size,
		}
	}
	return out, nil
}

func (m *Manager) handleCDPEvent(sessionID, method string, params json.RawMessage) {
	if sessionID == "" {
		switch method {
		case "Target.targetCreated":
			m.onTargetCreated(params)
		case "Target.targetInfoChanged":
			m.onTargetInfoChanged(params)
		case "Target.targetDestroyed":
			m.onTargetDestroyed(params)
		}
		return
	}

	t := m.bySession[sessionID]
	if t == nil {
		return
	}

	switch method {
	case "Page.screencastFrame":
		m.onScreencastFrame(t, sessionID, params)
	case "Page.frameNavigated":
		m.onFrameNavigated(t, sessionID, params)
	case "Page.navigatedWithinDocument":
		m.onNavigatedWithinDocument(t, sessionID, params)
	case "Page.frameStartedLoading":
		if !t.loading {
			t.loading = true
			m.broadcastTabState(t)
		}
	case "Page.frameStoppedLoading":
		if t.loading {
			t.loading = false
			m.broadcastTabState(t)
		}
		go m.refreshNavHistory(m.cdp, sessionID)
	case "Page.javascriptDialogOpening":
		m.onDialogOpening(t, sessionID, params)
	}
}

type targetInfoPayload struct {
	TargetInfo struct {
		TargetID string `json:"targetId"`
		Type     string `json:"type"`
		Title    string `json:"title"`
		URL      string `json:"url"`
		OpenerID string `json:"openerId"`
	} `json:"targetInfo"`
}

func (m *Manager) onTargetCreated(params json.RawMessage) {
	var p targetInfoPayload
	if err := json.Unmarshal(params, &p); err != nil {
		m.cdp.fail(fmt.Errorf("decode Target.targetCreated: %w", err))
		return
	}
	info := p.TargetInfo
	if info.Type != "page" || info.OpenerID == "" {
		return
	}
	if _, exists := m.byTarget[info.TargetID]; exists {
		return
	}
	opener := m.byTarget[info.OpenerID]
	if opener == nil {
		return
	}
	go m.adoptPopupTarget(m.cdp, opener.name, opener.workspace, opener.width, opener.height, opener.dpr, info.TargetID, info.URL, info.Title)
}

func (m *Manager) adoptPopupTarget(cdp *cdpClient, openerName, ws string, w, h uint32, dpr float32, targetID, rawURL, rawTitle string) {
	sid, err := bindTarget(cdp.ctx, cdp, targetID, w, h, dpr, false)
	if err != nil {
		return
	}
	t := &tab{
		name:      ids.Name("tabs", ids.New()),
		workspace: ws,
		targetID:  targetID,
		sessionID: sid,
		url:       sanitizeUTF8(rawURL),
		title:     sanitizeUTF8(rawTitle),
		width:     w,
		height:    h,
		dpr:       dpr,
		viewers:   make(map[uint64]*Viewer),
	}
	if err := m.do(cdp.ctx, func() error {
		if m.cdp != cdp {
			return errClosed
		}
		m.tabs[t.name] = t
		m.order = append(m.order, t.name)
		m.bySession[sid] = t
		m.byTarget[targetID] = t
		m.stopEmptyTimer()
		pb := t.proto()
		m.publish(&nodev1.Event{Kind: &nodev1.Event_BrowserTab{BrowserTab: &nodev1.BrowserTabChanged{Tab: cloneTab(pb)}}})
		if opener := m.tabs[openerName]; opener != nil {
			for _, v := range opener.viewers {
				v.enqueue(&nodev1.AttachTabResponse{Kind: &nodev1.AttachTabResponse_OpenUrl{OpenUrl: t.name}})
			}
		}
		return nil
	}); err != nil {
		return
	}
	go m.refreshNavHistory(cdp, sid)
}

func (m *Manager) onTargetInfoChanged(params json.RawMessage) {
	var p targetInfoPayload
	if err := json.Unmarshal(params, &p); err != nil {
		m.cdp.fail(fmt.Errorf("decode Target.targetInfoChanged: %w", err))
		return
	}
	info := p.TargetInfo
	t := m.byTarget[info.TargetID]
	if t == nil {
		return
	}
	changed := false
	if info.URL != "" && t.url != info.URL {
		t.url = sanitizeUTF8(info.URL)
		changed = true
	}
	if info.Title != "" && t.title != info.Title {
		t.title = sanitizeUTF8(info.Title)
		changed = true
	}
	if changed {
		m.broadcastTabState(t)
	}
}

func (m *Manager) onTargetDestroyed(params json.RawMessage) {
	var p struct {
		TargetID string `json:"targetId"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		m.cdp.fail(fmt.Errorf("decode Target.targetDestroyed: %w", err))
		return
	}
	if t := m.byTarget[p.TargetID]; t != nil {
		m.removeTab(t)
	}
}

func (m *Manager) onScreencastFrame(t *tab, sid string, params json.RawMessage) {
	var p struct {
		Data      string `json:"data"`
		SessionID int64  `json:"sessionId"`
		Metadata  struct {
			DeviceWidth  float64 `json:"deviceWidth"`
			DeviceHeight float64 `json:"deviceHeight"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		m.cdp.fail(fmt.Errorf("decode Page.screencastFrame: %w", err))
		return
	}
	cdp := m.cdp
	go func() {
		if err := cdp.Call(cdp.ctx, sid, "Page.screencastFrameAck", map[string]any{"sessionId": p.SessionID}, nil); err != nil && cdp.ctx.Err() == nil {
			cdp.fail(err)
		}
	}()

	raw, err := base64.StdEncoding.DecodeString(p.Data)
	if err != nil {
		m.cdp.fail(fmt.Errorf("decode screencast base64: %w", err))
		return
	}
	t.frameSeq++
	w, h := t.width, t.height
	if p.Metadata.DeviceWidth > 0 {
		w = uint32(math.Round(p.Metadata.DeviceWidth))
	}
	if p.Metadata.DeviceHeight > 0 {
		h = uint32(math.Round(p.Metadata.DeviceHeight))
	}
	frame := &nodev1.BrowserFrame{
		Seq:    t.frameSeq,
		Format: nodev1.BrowserFrameFormat_BROWSER_FRAME_FORMAT_JPEG,
		Width:  w,
		Height: h,
		Data:   raw,
	}
	t.lastFrame = frame
	for _, v := range t.viewers {
		v.offerFrame(frame)
	}
}

func (m *Manager) onFrameNavigated(t *tab, sid string, params json.RawMessage) {
	var p struct {
		Frame struct {
			ParentID string `json:"parentId"`
			URL      string `json:"url"`
		} `json:"frame"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		m.cdp.fail(fmt.Errorf("decode Page.frameNavigated: %w", err))
		return
	}
	if p.Frame.ParentID != "" || p.Frame.URL == "" || t.url == p.Frame.URL {
		return
	}
	t.url = sanitizeUTF8(p.Frame.URL)
	m.broadcastTabState(t)
	go m.refreshNavHistory(m.cdp, sid)
}

func (m *Manager) onNavigatedWithinDocument(t *tab, sid string, params json.RawMessage) {
	var p struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		m.cdp.fail(fmt.Errorf("decode Page.navigatedWithinDocument: %w", err))
		return
	}
	if p.URL == "" || t.url == p.URL {
		return
	}
	t.url = sanitizeUTF8(p.URL)
	m.broadcastTabState(t)
	go m.refreshNavHistory(m.cdp, sid)
}

func (m *Manager) onDialogOpening(t *tab, sid string, params json.RawMessage) {
	var p struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		m.cdp.fail(fmt.Errorf("decode Page.javascriptDialogOpening: %w", err))
		return
	}
	cdp := m.cdp
	accept := p.Type == "alert"
	notice := formatDialogNotice(p.Type, p.Message)
	for _, v := range t.viewers {
		v.enqueue(&nodev1.AttachTabResponse{Kind: &nodev1.AttachTabResponse_Notice{Notice: notice}})
	}
	go func() {
		if err := cdp.Call(cdp.ctx, sid, "Page.handleJavaScriptDialog", map[string]any{"accept": accept}, nil); err != nil && cdp.ctx.Err() == nil {
			cdp.fail(err)
		}
	}()
}

func (m *Manager) refreshNavHistory(cdp *cdpClient, sid string) {
	var hist navHistory
	if err := cdp.Call(cdp.ctx, sid, "Page.getNavigationHistory", nil, &hist); err != nil {
		return
	}
	canBack := hist.CurrentIndex > 0
	canForward := hist.CurrentIndex >= 0 && hist.CurrentIndex < len(hist.Entries)-1
	var curURL, curTitle string
	if hist.CurrentIndex >= 0 && hist.CurrentIndex < len(hist.Entries) {
		curURL = hist.Entries[hist.CurrentIndex].URL
		curTitle = hist.Entries[hist.CurrentIndex].Title
	}
	_ = m.do(cdp.ctx, func() error {
		t := m.bySession[sid]
		if t == nil {
			return nil
		}
		changed := t.canGoBack != canBack || t.canGoForward != canForward
		t.canGoBack = canBack
		t.canGoForward = canForward
		if curURL != "" && t.url != curURL {
			t.url = sanitizeUTF8(curURL)
			changed = true
		}
		if curTitle != "" && t.title != curTitle {
			t.title = sanitizeUTF8(curTitle)
			changed = true
		}
		if changed {
			m.broadcastTabState(t)
		}
		return nil
	})
}

func (m *Manager) broadcastTabState(t *tab) {
	pb := t.proto()
	m.publish(&nodev1.Event{Kind: &nodev1.Event_BrowserTab{BrowserTab: &nodev1.BrowserTabChanged{Tab: cloneTab(pb)}}})
	for _, v := range t.viewers {
		v.enqueue(&nodev1.AttachTabResponse{Kind: &nodev1.AttachTabResponse_State{State: pb}})
	}
}

func bindTarget(ctx context.Context, cdp *cdpClient, targetID string, w, h uint32, dpr float32, mobile bool) (string, error) {
	var attached struct {
		SessionID string `json:"sessionId"`
	}
	if err := cdp.Call(ctx, "", "Target.attachToTarget", map[string]any{
		"targetId": targetID,
		"flatten":  true,
	}, &attached); err != nil {
		return "", connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
	}
	sid := attached.SessionID
	if err := cdp.Call(ctx, sid, "Page.enable", nil, nil); err != nil {
		return "", connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
	}
	if err := cdp.Call(ctx, sid, "Page.addScriptToEvaluateOnNewDocument", map[string]any{"source": annotateScript}, nil); err != nil {
		return "", connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
	}
	if err := cdp.Call(ctx, sid, "Runtime.evaluate", map[string]any{"expression": annotateScript}, nil); err != nil {
		return "", connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
	}
	if err := applyMetrics(ctx, cdp, sid, w, h, dpr, mobile); err != nil {
		return "", connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
	}
	return sid, nil
}

func applyMetrics(ctx context.Context, cdp *cdpClient, sid string, w, h uint32, dpr float32, mobile bool) error {
	if dpr <= 0 {
		dpr = 1
	}
	if dpr > 3 {
		dpr = 3
	}
	return cdp.Call(ctx, sid, "Emulation.setDeviceMetricsOverride", map[string]any{
		"width":             w,
		"height":            h,
		"deviceScaleFactor": float64(dpr),
		"mobile":            mobile,
	}, nil)
}

func sanitizeUTF8(s string) string {
	return strings.ToValidUTF8(s, "\uFFFD")
}

func clampScreenshotClip(r *nodev1.BrowserRect, vw, vh uint32, dpr float32, pad float64) (x, y, w, h, scale float64) {
	maxW, maxH := float64(vw), float64(vh)
	x1 := math.Max(0, float64(r.X)-pad)
	y1 := math.Max(0, float64(r.Y)-pad)
	x2 := math.Min(maxW, float64(r.X+r.Width)+pad)
	y2 := math.Min(maxH, float64(r.Y+r.Height)+pad)
	w = math.Max(1, x2-x1)
	h = math.Max(1, y2-y1)
	x = math.Min(x1, math.Max(0, maxW-w))
	y = math.Min(y1, math.Max(0, maxH-h))

	scale = math.Min(math.Max(float64(dpr), 1), 2)
	if longest := math.Max(w, h); longest*scale > maxScreenshotSide {
		scale = maxScreenshotSide / longest
	}
	return x, y, w, h, scale
}

func cloneTab(pb *nodev1.BrowserTab) *nodev1.BrowserTab {
	return proto.Clone(pb).(*nodev1.BrowserTab)
}

func formatDialogNotice(dialogType, message string) string {
	msg := sanitizeUTF8(strings.TrimSpace(message))
	switch dialogType {
	case "alert":
		if msg != "" {
			return fmt.Sprintf(l10n.T("Page alert (confirmed automatically): %s"), msg)
		}
		return l10n.T("The page showed an alert; confirmed automatically")
	case "beforeunload":
		return l10n.T("The page asked to confirm leaving; cancelled automatically")
	default:
		if msg != "" {
			return fmt.Sprintf(l10n.T("Page confirm dialog (cancelled automatically): %s"), msg)
		}
		return l10n.T("The page showed a confirm dialog; cancelled automatically")
	}
}
