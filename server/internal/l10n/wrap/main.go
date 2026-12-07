// Command wrap moves the server's hard-coded Chinese text behind l10n.T.
//
//	go run ./internal/l10n/wrap extract   writes ../scripts/i18n/server.zh.json (every Chinese text)
//	go run ./internal/l10n/wrap rewrite   puts the English from ../scripts/i18n/server.en.json in the
//	                                      code and regenerates internal/l10n/zh.go
//
// Run it from the server directory. A printf-style call whose only argument
// is the text becomes f("%s", l10n.T(…)), so vet still sees a constant format.
// Constants, struct tags and lines marked i18n-ignore are left alone; text
// compared with == or in a case is reported for a look.
package main

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

var cjk = regexp.MustCompile(`[\x{3000}-\x{303f}\x{4e00}-\x{9fff}\x{ff00}-\x{ffef}]`)

const importPath = "github.com/1molchuan/trizano/server/internal/l10n"

type edit struct {
	start, end int
	text       string
}

func main() {
	if len(os.Args) != 2 || (os.Args[1] != "extract" && os.Args[1] != "rewrite") {
		fmt.Fprintln(os.Stderr, "usage: wrap extract|rewrite")
		os.Exit(2)
	}
	rewrite := os.Args[1] == "rewrite"
	en := map[string]string{}
	if rewrite {
		data, err := os.ReadFile("../scripts/i18n/server.en.json")
		check(err)
		check(json.Unmarshal(data, &en))
	}
	var keys []string
	seen := map[string]bool{}
	zhOf := map[string]string{}
	var problems []string
	missing := 0
	changed := 0

	english := func(key, where string) string {
		if !seen[key] {
			seen[key] = true
			keys = append(keys, key)
		}
		if !rewrite {
			return key
		}
		e, ok := en[key]
		if !ok || e == "" {
			missing++
			problems = append(problems, where+": no English for "+strconv.Quote(key))
			return key
		}
		if verbs(key) != verbs(e) {
			problems = append(problems, fmt.Sprintf("%s: format verbs differ: %q → %q", where, key, e))
		}
		if _, dup := zhOf[e]; !dup {
			zhOf[e] = key
		}
		return e
	}

	var files []string
	check(filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" || d.Name() == "gen" || path == "internal/l10n" || d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
			files = append(files, path)
		}
		return nil
	}))

	for _, file := range files {
		src, err := os.ReadFile(file)
		check(err)
		if !cjk.Match(src) {
			continue
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, file, src, parser.ParseComments)
		check(err)
		lines := strings.Split(string(src), "\n")
		off := func(p token.Pos) int { return fset.Position(p).Offset }
		where := func(n ast.Node) string { return fmt.Sprintf("%s:%d", file, fset.Position(n.Pos()).Line) }

		var edits []edit
		parents := []ast.Node{}
		inConst := 0
		ast.Inspect(f, func(n ast.Node) bool {
			if n == nil {
				if last := parents[len(parents)-1]; isConst(last) {
					inConst--
				}
				parents = parents[:len(parents)-1]
				return true
			}
			parent := ast.Node(nil)
			if len(parents) > 0 {
				parent = parents[len(parents)-1]
			}
			parents = append(parents, n)
			if isConst(n) {
				inConst++
			}
			switch x := n.(type) {
			case *ast.ImportSpec, *ast.Field:
				if fld, ok := x.(*ast.Field); ok && fld.Tag != nil {
					// Visit the type, not the tag.
					return true
				}
				if _, ok := x.(*ast.ImportSpec); ok {
					return false
				}
			case *ast.BasicLit:
				if x.Kind != token.STRING {
					return true
				}
				if fld, ok := parent.(*ast.Field); ok && fld.Tag == x {
					return true
				}
				s, err := strconv.Unquote(x.Value)
				if err != nil || !cjk.MatchString(s) {
					return true
				}
				line := lines[fset.Position(x.Pos()).Line-1]
				if strings.Contains(line, "i18n-ignore") {
					return true
				}
				if inConst > 0 {
					problems = append(problems, where(x)+": Chinese constant left alone: "+short(x.Value))
					return true
				}
				switch p := parent.(type) {
				case *ast.BinaryExpr:
					if p.Op == token.EQL || p.Op == token.NEQ {
						problems = append(problems, where(x)+": Chinese compared as a value, check it")
					}
				case *ast.CaseClause:
					problems = append(problems, where(x)+": Chinese in a case, check it")
				case *ast.CallExpr:
					if isT(p) {
						return true
					}
				}
				key := s
				onlyFormat := false
				if call, ok := parent.(*ast.CallExpr); ok {
					if i := formatIndex(call); i >= 0 && i < len(call.Args) && call.Args[i] == x && len(call.Args) == i+1 {
						onlyFormat = true
						key = strings.ReplaceAll(key, "%%", "%")
					}
				}
				e := english(key, where(x))
				lit := quote(e, x.Value[0] == '`')
				text := "l10n.T(" + lit + ")"
				if onlyFormat {
					text = `"%s", ` + text
				}
				edits = append(edits, edit{off(x.Pos()), off(x.End()), text})
			}
			return true
		})
		if !rewrite || len(edits) == 0 {
			continue
		}
		sort.Slice(edits, func(i, j int) bool { return edits[i].start < edits[j].start })
		var b strings.Builder
		at := 0
		for _, e := range edits {
			b.Write(src[at:e.start])
			b.WriteString(e.text)
			at = e.end
		}
		b.Write(src[at:])
		out := addImport(b.String(), f, fset)
		check(os.WriteFile(file, []byte(out), 0o644))
		changed++
	}

	if !rewrite {
		data, _ := json.MarshalIndent(keys, "", " ")
		check(os.WriteFile("../scripts/i18n/server.zh.json", append(data, '\n'), 0o644))
		fmt.Printf("%d texts\n", len(keys))
	} else {
		writeCatalog(zhOf)
		if changed > 0 {
			out, err := exec.Command("gofmt", "-l", "-w", ".").CombinedOutput()
			if err != nil {
				fmt.Println("gofmt:", string(out))
			}
		}
		fmt.Printf("%d files rewritten, %d missing English\n", changed, missing)
	}
	for _, p := range problems {
		fmt.Println(p)
	}
}

func isConst(n ast.Node) bool {
	g, ok := n.(*ast.GenDecl)
	return ok && g.Tok == token.CONST
}

func isT(c *ast.CallExpr) bool {
	sel, ok := c.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == "l10n" && sel.Sel.Name == "T"
}

// formatIndex is the index of the format argument of a printf-style call, or -1.
func formatIndex(c *ast.CallExpr) int {
	var pkg, name string
	switch fn := c.Fun.(type) {
	case *ast.SelectorExpr:
		name = fn.Sel.Name
		if id, ok := fn.X.(*ast.Ident); ok {
			pkg = id.Name
		}
	case *ast.Ident:
		name = fn.Name
	default:
		return -1
	}
	switch {
	case name == "Fprintf" || name == "Appendf" || (pkg == "connect" && name == "Errorf"):
		return 1
	case slices.Contains([]string{"Errorf", "Sprintf", "Printf", "Fatalf", "Logf", "Skipf", "Panicf"}, name):
		return 0
	case (pkg == "cliui" || pkg == "") && slices.Contains([]string{"Info", "Done", "Warn", "Fail"}, name):
		return 0
	}
	return -1
}

var verbRe = regexp.MustCompile(`%[-+# 0]*(\[\d+\])?(\d+|\*)?(\.(\d+|\*))?[a-zA-Z%]`)

func verbs(s string) string {
	v := verbRe.FindAllString(s, -1)
	sort.Strings(v)
	return strings.Join(v, ",")
}

func quote(s string, raw bool) string {
	if raw && !strings.Contains(s, "`") && strings.Contains(s, "\n") {
		return "`" + s + "`"
	}
	return strconv.Quote(s)
}

func short(s string) string {
	if len(s) > 80 {
		return s[:80] + "…"
	}
	return s
}

func addImport(src string, f *ast.File, fset *token.FileSet) string {
	for _, imp := range f.Imports {
		if imp.Path.Value == strconv.Quote(importPath) {
			return src
		}
	}
	line := "\t" + strconv.Quote(importPath) + "\n"
	for _, d := range f.Decls {
		g, ok := d.(*ast.GenDecl)
		if !ok || g.Tok != token.IMPORT {
			continue
		}
		if g.Lparen.IsValid() {
			at := fset.Position(g.Rparen).Offset
			return src[:at] + "\n" + line + src[at:]
		}
		at := fset.Position(g.End()).Offset
		return src[:at] + "\n\nimport " + strconv.Quote(importPath) + src[at:]
	}
	at := fset.Position(f.Name.End()).Offset
	return src[:at] + "\n\nimport " + strconv.Quote(importPath) + "\n" + src[at:]
}

func writeCatalog(zhOf map[string]string) {
	const path = "internal/l10n/zh.go"
	merged := map[string]string{}
	if data, err := os.ReadFile(path); err == nil {
		re := regexp.MustCompile(`(?m)^\t("(?:[^"\\]|\\.)*"):\s+("(?:[^"\\]|\\.)*"),$`)
		for _, m := range re.FindAllStringSubmatch(string(data), -1) {
			k, _ := strconv.Unquote(m[1])
			v, _ := strconv.Unquote(m[2])
			merged[k] = v
		}
	}
	for e, z := range zhOf {
		if _, ok := merged[e]; !ok {
			merged[e] = z
		}
	}
	// Drop what no l10n.T uses any more.
	used := map[string]bool{}
	tRe := regexp.MustCompile("l10n\\.T\\((\"(?:[^\"\\\\]|\\\\.)*\"|`[^`]*`)\\)")
	filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(path, ".go") {
			data, _ := os.ReadFile(path)
			for _, m := range tRe.FindAllStringSubmatch(string(data), -1) {
				if k, err := strconv.Unquote(m[1]); err == nil {
					used[k] = true
				}
			}
		}
		return nil
	})
	var ks []string
	for k := range merged {
		if used[k] {
			ks = append(ks, k)
		}
	}
	sort.Strings(ks)
	var b strings.Builder
	b.WriteString("// Code generated by internal/l10n/wrap; entries may be added by hand.\n\npackage l10n\n\n// zh is the Chinese for the server's English text.\nvar zh = map[string]string{\n")
	for _, k := range ks {
		fmt.Fprintf(&b, "\t%s: %s,\n", strconv.Quote(k), strconv.Quote(merged[k]))
	}
	b.WriteString("}\n")
	check(os.WriteFile(path, []byte(b.String()), 0o644))
	exec.Command("gofmt", "-w", path).Run()
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
