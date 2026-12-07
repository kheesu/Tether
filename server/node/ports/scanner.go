// Package ports discovers listening development servers on the node and stops them.
package ports

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"net/http"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect/v2"
	"golang.org/x/net/html"
	"google.golang.org/protobuf/proto"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

const (
	// ScanInterval is the period between scans in WatchPorts.
	ScanInterval  = 3 * time.Second
	probeTimeout  = time.Second
	maxProbeBytes = 64 << 10
	maxTitleRunes = 64
)

// rawPort is one listening TCP socket collected by a platform scanner.
type rawPort struct {
	Port    uint32
	PID     uint32
	Process string
	Cmdline string
	Cwd     string
}

type portPIDKey struct {
	port uint32
	pid  uint32
}

type htmlProbeResult struct {
	isHTML bool
	title  string
}

var (
	probeClient = &http.Client{Timeout: probeTimeout}
	probeMu     sync.Mutex
	probeCache  = make(map[portPIDKey]htmlProbeResult)
)

// Scan discovers listening development servers on the node, keeping only ports
// attributed to a workspace or serving text/html on GET /.
func Scan(ctx context.Context, workspaces []*nodev1.Workspace, excludedPIDs map[int]bool) ([]*nodev1.ListeningPort, error) {
	raw, err := scanListeningPorts(ctx)
	if err != nil {
		return nil, connect.Errorf(connect.CodeInternal, l10n.T("Couldn't scan listening ports: %v"), err)
	}

	seen := make(map[portPIDKey]bool, len(raw))
	filtered := make([]rawPort, 0, len(raw))
	for _, r := range raw {
		if excludedPIDs[int(r.PID)] {
			continue
		}
		k := portPIDKey{port: r.Port, pid: r.PID}
		if seen[k] {
			continue
		}
		seen[k] = true
		filtered = append(filtered, r)
	}

	// Prune cache entries for processes that are no longer listening.
	probeMu.Lock()
	for k := range probeCache {
		if !seen[k] {
			delete(probeCache, k)
		}
	}
	probeMu.Unlock()

	results := make([]*nodev1.ListeningPort, len(filtered))
	var wg sync.WaitGroup
	for i, r := range filtered {
		wg.Go(func() {
			cwd := sanitizeUTF8(filepath.ToSlash(strings.TrimRight(r.Cwd, `/\`)))
			cmdline := sanitizeUTF8(r.Cmdline)
			proc := sanitizeUTF8(r.Process)
			ws := matchWorkspace(workspaces, cwd, cmdline)
			probe := cachedHTMLProbe(ctx, portPIDKey{port: r.Port, pid: r.PID})
			if ws == nil && !probe.isHTML {
				return
			}
			wsName, wsTitle := "", ""
			if ws != nil {
				wsName = ws.Name
				wsTitle = ws.Title
			}
			name := resolveName(r.Port, probe.title, proc, cmdline, cwd, wsTitle)
			results[i] = &nodev1.ListeningPort{
				Port:      r.Port,
				Pid:       r.PID,
				Process:   proc,
				Cmdline:   cmdline,
				Cwd:       cwd,
				Workspace: wsName,
				Name:      sanitizeUTF8(name),
			}
		})
	}
	wg.Wait()

	out := make([]*nodev1.ListeningPort, 0, len(results))
	for _, p := range results {
		if p != nil {
			out = append(out, p)
		}
	}
	slices.SortFunc(out, func(a, b *nodev1.ListeningPort) int {
		if c := cmp.Compare(a.Port, b.Port); c != 0 {
			return c
		}
		return cmp.Compare(a.Pid, b.Pid)
	})
	return out, nil
}

// Equal reports whether two port snapshots are identical.
func Equal(a, b []*nodev1.ListeningPort) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !proto.Equal(a[i], b[i]) {
			return false
		}
	}
	return true
}

func cachedHTMLProbe(ctx context.Context, k portPIDKey) htmlProbeResult {
	probeMu.Lock()
	if res, ok := probeCache[k]; ok {
		probeMu.Unlock()
		return res
	}
	probeMu.Unlock()

	res := probeHTML(ctx, k.port)
	if ctx.Err() == nil {
		probeMu.Lock()
		probeCache[k] = res
		probeMu.Unlock()
	}
	return res
}

func matchWorkspace(wsList []*nodev1.Workspace, cwd, cmdline string) *nodev1.Workspace {
	var best *nodev1.Workspace
	bestLen := -1
	if cwd != "" {
		for _, ws := range wsList {
			p := strings.TrimRight(filepath.ToSlash(ws.Path), "/")
			if p == "" {
				continue
			}
			if pathHasPrefix(cwd, p) && len(p) > bestLen {
				best = ws
				bestLen = len(p)
			}
		}
		if best != nil {
			return best
		}
	}
	if cmdline != "" {
		normCmd := strings.ReplaceAll(cmdline, `\`, "/")
		for _, ws := range wsList {
			p := strings.TrimRight(filepath.ToSlash(ws.Path), "/")
			if p == "" {
				continue
			}
			if cmdContainsPath(normCmd, p) && len(p) > bestLen {
				best = ws
				bestLen = len(p)
			}
		}
	}
	return best
}

func pathHasPrefix(target, prefix string) bool {
	return target == prefix || strings.HasPrefix(target, prefix+"/")
}

func cmdContainsPath(cmd, p string) bool {
	idx := 0
	for {
		pos := strings.Index(cmd[idx:], p)
		if pos < 0 {
			return false
		}
		start := idx + pos
		end := start + len(p)
		leftOK := start == 0 || isPathBoundary(cmd[start-1])
		rightOK := end == len(cmd) || isPathBoundary(cmd[end]) || cmd[end] == '/'
		if leftOK && rightOK {
			return true
		}
		idx = start + 1
	}
}

func isPathBoundary(b byte) bool {
	return b == ' ' || b == '\t' || b == '"' || b == '\'' || b == '=' || b == ':' || b == ';'
}

func resolveName(port uint32, htmlTitle, proc, cmdline, cwd, wsTitle string) string {
	// 1. Validated HTML <title> from GET http://127.0.0.1:<port>/.
	if htmlTitle != "" {
		return htmlTitle
	}
	// 2. Workspace name (or cwd basename) + framework detected from cmdline.
	if fw := detectFramework(cmdline); fw != "" {
		project := wsTitle
		if project == "" && cwd != "" {
			project = path.Base(cwd)
		}
		if project != "" && project != "." && project != "/" {
			return fmt.Sprintf("%s (%s)", project, fw)
		}
		return fw
	}
	// 3. Entry script name or process name.
	if name := scriptOrProcess(proc, cmdline); name != "" {
		return name
	}
	// 4. Fallback :port.
	return fmt.Sprintf(":%d", port)
}

var placeholderTitles = map[string]bool{
	"vite app":          true,
	"vite + react":      true,
	"vite + react + ts": true,
	"vite + vue":        true,
	"vite + vue + ts":   true,
	"react app":         true,
	"create next app":   true,
	"document":          true,
	"untitled":          true,
	"localhost":         true,
	"index":             true,
	"welcome":           true,
	"home":              true,
	"app":               true,
}

func probeHTML(ctx context.Context, port uint32) htmlProbeResult {
	reqCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, fmt.Sprintf("http://127.0.0.1:%d/", port), nil)
	if err != nil {
		return htmlProbeResult{}
	}
	req.Header.Set("Accept", "text/html")
	res, err := probeClient.Do(req)
	if err != nil {
		return htmlProbeResult{}
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return htmlProbeResult{}
	}
	if !strings.Contains(strings.ToLower(res.Header.Get("Content-Type")), "text/html") {
		return htmlProbeResult{}
	}
	title := collapseSpaces(extractHTMLTitle(io.LimitReader(res.Body, maxProbeBytes)))
	if title == "" || placeholderTitles[strings.ToLower(title)] {
		return htmlProbeResult{isHTML: true}
	}
	return htmlProbeResult{isHTML: true, title: truncateRunes(title, maxTitleRunes)}
}

func extractHTMLTitle(r io.Reader) string {
	z := html.NewTokenizer(r)
	inTitle := false
	var b strings.Builder
	for {
		switch z.Next() {
		case html.ErrorToken:
			return b.String()
		case html.StartTagToken:
			name, _ := z.TagName()
			if strings.EqualFold(string(name), "title") {
				inTitle = true
			}
		case html.EndTagToken:
			name, _ := z.TagName()
			if strings.EqualFold(string(name), "title") || strings.EqualFold(string(name), "head") {
				return b.String()
			}
		case html.TextToken:
			if inTitle {
				b.Write(z.Text())
			}
		}
	}
}

var frameworks = []struct {
	token string
	label string
}{
	{"storybook", "storybook"},
	{"vite", "vite"},
	{"next", "next"},
	{"nuxt", "nuxt"},
	{"astro", "astro"},
	{"svelte-kit", "sveltekit"},
	{"remix", "remix"},
	{"webpack", "webpack"},
	{"parcel", "parcel"},
	{"rsbuild", "rsbuild"},
	{"esbuild", "esbuild"},
	{"uvicorn", "uvicorn"},
	{"gunicorn", "gunicorn"},
	{"flask", "flask"},
	{"manage.py", "django"},
	{"django", "django"},
	{"hugo", "hugo"},
	{"jekyll", "jekyll"},
}

func detectFramework(cmdline string) string {
	lower := strings.ToLower(cmdline)
	tokens := strings.FieldsFunc(lower, func(r rune) bool {
		return r == ' ' || r == '\t' || r == '/' || r == '\\' || r == '"' || r == '\'' || r == ':' || r == '='
	})
	for _, fw := range frameworks {
		for _, tok := range tokens {
			if tok == fw.token || tok == fw.token+".js" || tok == fw.token+".mjs" || tok == fw.token+".cjs" {
				return fw.label
			}
		}
	}
	return ""
}

var interpreters = map[string]bool{
	"node": true, "nodejs": true, "bun": true, "deno": true,
	"python": true, "python3": true, "ruby": true, "php": true,
	"tsx": true, "ts-node": true, "perl": true,
}

func scriptOrProcess(proc, cmdline string) string {
	base := strings.TrimSuffix(strings.ToLower(proc), ".exe")
	if interpreters[base] && cmdline != "" {
		args := strings.Fields(cmdline)
		for i := 1; i < len(args); i++ {
			a := strings.Trim(args[i], `"'`)
			if a == "" || strings.HasPrefix(a, "-") {
				continue
			}
			if (base == "python" || base == "python3") && args[i-1] == "-m" {
				return a
			}
			name := path.Base(strings.ReplaceAll(a, `\`, "/"))
			if name != "" && name != "." && name != "/" {
				return name
			}
		}
	}
	return proc
}

func collapseSpaces(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func truncateRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	n := 0
	for i := range s {
		if n == max {
			return s[:i] + "…"
		}
		n++
	}
	return s
}

func sanitizeUTF8(s string) string {
	return strings.ToValidUTF8(s, "\uFFFD")
}
