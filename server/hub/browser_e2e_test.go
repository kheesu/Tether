package hub_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/gen/tether/node/v1/nodev1connect"
	"github.com/kheesu/tether/server/hub"
)

// TestBrowserThroughHub exercises CreateTab, AttachTab over the hub's WebSocket
// bridge, mouse click forwarding, and CaptureAnnotation with a real Chromium.
func TestBrowserThroughHub(t *testing.T) {
	if os.Getenv("TETHER_TEST_BROWSER") != "1" {
		t.Skip("set TETHER_TEST_BROWSER=1 to run real Chromium browser test")
	}

	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write([]byte(`<!doctype html>
<html>
<head><title>Browser E2E</title></head>
<body style="margin:0;padding:40px;background:#fff;">
  <button id="action-btn" data-source-loc="src/App.tsx:42" style="width:200px;height:60px;font-size:18px;" onclick="this.textContent='Clicked!'">Click me</button>
</body>
</html>`))
	}))
	defer page.Close()

	th := startHub(t, tools(t), hub.Config{})
	waitFor(t, th.events, "local node online", nodeOnline("nodes/"+th.local))
	api := th.client("/nodes/" + th.local)
	browser := nodev1connect.NewBrowserServiceClient(api)

	created, err := browser.CreateTab(th.ctx, &nodev1.CreateTabRequest{
		Url:    page.URL,
		Width:  800,
		Height: 600,
	})
	if err != nil {
		t.Fatal(err)
	}
	tabName := created.Tab.Name

	wsURL := "ws" + strings.TrimPrefix(th.url, "http") + "/nodes/" + th.local + "/tether.node.v1.BrowserService/AttachTab"
	conn, _, err := websocket.Dial(th.ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer " + th.token}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	conn.SetReadLimit(-1)

	send := func(req *nodev1.AttachTabRequest) {
		t.Helper()
		data, err := proto.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		if err := conn.Write(th.ctx, websocket.MessageBinary, data); err != nil {
			t.Fatal(err)
		}
	}

	send(&nodev1.AttachTabRequest{Kind: &nodev1.AttachTabRequest_StartTab{StartTab: tabName}})
	send(&nodev1.AttachTabRequest{Kind: &nodev1.AttachTabRequest_Viewport{Viewport: &nodev1.BrowserViewport{
		Width: 800, Height: 600, Dpr: 1, Locked: true,
	}}})

	// Wait for at least one frame over the WS bridge.
	frameCtx, cancelFrame := context.WithTimeout(th.ctx, 15*time.Second)
	defer cancelFrame()
	var gotFrame *nodev1.BrowserFrame
	for gotFrame == nil {
		_, data, err := conn.Read(frameCtx)
		if err != nil {
			t.Fatalf("waiting for browser frame: %v", err)
		}
		res := new(nodev1.AttachTabResponse)
		if err := proto.Unmarshal(data, res); err != nil {
			t.Fatal(err)
		}
		if f := res.GetFrame(); f != nil && len(f.Data) > 0 {
			gotFrame = f
			send(&nodev1.AttachTabRequest{Kind: &nodev1.AttachTabRequest_FrameAck{FrameAck: f.Seq}})
		}
	}

	// Click the button at (100, 70) — inside the 200x60 button positioned at (40, 40).
	send(&nodev1.AttachTabRequest{Kind: &nodev1.AttachTabRequest_Mouse{Mouse: &nodev1.BrowserMouseInput{
		Kind: nodev1.BrowserMouseKind_BROWSER_MOUSE_KIND_DOWN, X: 100, Y: 70, Button: 0, Clicks: 1,
	}}})
	send(&nodev1.AttachTabRequest{Kind: &nodev1.AttachTabRequest_Mouse{Mouse: &nodev1.BrowserMouseInput{
		Kind: nodev1.BrowserMouseKind_BROWSER_MOUSE_KIND_UP, X: 100, Y: 70, Button: 0, Clicks: 1,
	}}})

	// Poll CaptureAnnotation until the click handler updates the button text.
	var ann *nodev1.CaptureAnnotationResponse
	deadline := time.Now().Add(5 * time.Second)
	for {
		ann, err = browser.CaptureAnnotation(th.ctx, &nodev1.CaptureAnnotationRequest{
			Tab:            tabName,
			Rect:           &nodev1.BrowserRect{X: 100, Y: 70},
			WithScreenshot: true,
		})
		if err == nil && ann.GetElement().GetText() == "Clicked!" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("button text did not update after click: err=%v ann=%v", err, ann)
		}
		time.Sleep(100 * time.Millisecond)
	}

	if ann.Element.Source != "src/App.tsx:42" {
		t.Errorf("source = %q, want %q", ann.Element.Source, "src/App.tsx:42")
	}
	if ann.Element.Selector != "#action-btn" {
		t.Errorf("selector = %q, want %q", ann.Element.Selector, "#action-btn")
	}
	if ann.Screenshot == nil || ann.Screenshot.Id == "" {
		t.Fatalf("expected screenshot attachment, got %v", ann.Screenshot)
	}

	// Verify the stored screenshot attachment is downloadable through the hub.
	req, err := http.NewRequestWithContext(th.ctx, http.MethodGet, th.url+"/nodes/"+th.local+"/attachments/"+ann.Screenshot.Id, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+th.token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || len(body) < 8 || string(body[:4]) != "\x89PNG" {
		t.Fatalf("unexpected screenshot attachment response: status=%d len=%d", resp.StatusCode, len(body))
	}
}
