package main

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var (
	privateIPv4Re = regexp.MustCompile(`(?:^|[^0-9.])((?:10\.\d{1,3}|172\.(?:1[6-9]|2\d|3[01])|192\.168)\.\d{1,3}\.\d{1,3})(?:[^0-9.]|$)`)
	secretTokenRes = []*regexp.Regexp{
		regexp.MustCompile(`ghp_[A-Za-z0-9]{20,}`),
		regexp.MustCompile(`gho_[A-Za-z0-9]{20,}`),
		regexp.MustCompile(`github_pat_[A-Za-z0-9_]{20,}`),
		regexp.MustCompile(`\bsk-[A-Za-z0-9]{20,}`),
		regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),
		regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`),
		regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`),
	}
	genericPrivateIPAllowlist = map[string]bool{
		"192.168.1.1":   true,
		"192.168.1.100": true,
		"192.168.0.1":   true,
	}
)

func parseYAMLFrontmatter(content string) (fields map[string]string, ok bool) {
	norm := strings.ReplaceAll(content, "\r\n", "\n")
	if !strings.HasPrefix(norm, "---\n") {
		return nil, false
	}
	rest := norm[4:]
	endIdx := strings.Index(rest, "\n---\n")
	if endIdx < 0 {
		if strings.HasSuffix(rest, "\n---") {
			endIdx = len(rest) - 4
		} else {
			return nil, false
		}
	}
	header := rest[:endIdx]
	fields = make(map[string]string)
	var activeKey string
	for _, rawLine := range strings.Split(header, "\n") {
		if strings.TrimSpace(rawLine) == "" || strings.HasPrefix(strings.TrimSpace(rawLine), "#") {
			continue
		}
		if (strings.HasPrefix(rawLine, " ") || strings.HasPrefix(rawLine, "\t")) && activeKey != "" {
			fields[activeKey] = strings.TrimSpace(fields[activeKey] + " " + strings.TrimSpace(rawLine))
			continue
		}
		colon := strings.Index(rawLine, ":")
		if colon <= 0 {
			continue
		}
		key := strings.TrimSpace(rawLine[:colon])
		val := strings.TrimSpace(rawLine[colon+1:])
		if idx := strings.Index(val, " #"); idx >= 0 && !strings.HasPrefix(val, `"`) && !strings.HasPrefix(val, `'`) {
			val = strings.TrimSpace(val[:idx])
		}
		activeKey = key
		fields[key] = val
	}
	return fields, true
}

func TestAgentDocsStructure(t *testing.T) {
	if data, err := os.ReadFile("AGENTS.md"); err == nil {
		if len(data) > 15*1024 {
			t.Fatalf("AGENTS.md exceeds 15 KB cap: %d bytes", len(data))
		}
		norm := strings.TrimPrefix(string(data), "\xef\xbb\xbf")
		if strings.HasPrefix(strings.ReplaceAll(norm, "\r\n", "\n"), "---\n") {
			t.Fatalf("AGENTS.md must not start with YAML frontmatter (---)")
		}
	}

	if entries, err := os.ReadDir(filepath.Join(".agents", "rules")); err == nil {
		validTriggers := map[string]bool{
			"always_on":      true,
			"model_decision": true,
			"glob":           true,
			"manual":         true,
		}
		for _, entry := range entries {
			if entry.IsDir() {
				t.Fatalf(".agents/rules must remain flat; found subdirectory %q", entry.Name())
			}
			if !strings.HasSuffix(entry.Name(), ".md") {
				continue
			}
			p := filepath.Join(".agents", "rules", entry.Name())
			raw, err := os.ReadFile(p)
			if err != nil {
				t.Fatalf("read rule %s: %v", p, err)
			}
			fm, ok := parseYAMLFrontmatter(string(raw))
			if !ok {
				t.Fatalf("%s missing valid YAML frontmatter", p)
			}
			trig := strings.Trim(fm["trigger"], `"' `)
			if !validTriggers[trig] {
				t.Fatalf("%s has invalid trigger %q (must be snake_case always_on|model_decision|glob|manual)", p, trig)
			}
			desc := strings.Trim(fm["description"], `"' `)
			if desc == "" {
				t.Fatalf("%s missing non-empty description in frontmatter", p)
			}
			if trig == "glob" {
				globsRaw := strings.TrimSpace(fm["globs"])
				if globsRaw == "" {
					t.Fatalf("%s has trigger: glob without globs field", p)
				}
				if strings.Contains(globsRaw, "*") && !(strings.HasPrefix(globsRaw, `"`) && strings.HasSuffix(globsRaw, `"`)) {
					t.Fatalf("%s globs containing '*' must be double-quoted, got %s", p, globsRaw)
				}
			}
		}
	}

	if entries, err := os.ReadDir(filepath.Join(".agents", "skills")); err == nil {
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			skillPath := filepath.Join(".agents", "skills", entry.Name(), "SKILL.md")
			raw, err := os.ReadFile(skillPath)
			if err != nil {
				t.Fatalf("skill dir %s missing SKILL.md: %v", entry.Name(), err)
			}
			fm, ok := parseYAMLFrontmatter(string(raw))
			if !ok {
				t.Fatalf("%s missing valid YAML frontmatter", skillPath)
			}
			if strings.Trim(fm["name"], `"' `) == "" || strings.Trim(fm["description"], `"' `) == "" {
				t.Fatalf("%s frontmatter must include non-empty name and description", skillPath)
			}
		}
	}
}

func TestNoHardcodedSecretsOrStudioIPs(t *testing.T) {
	checkFile := func(path string) {
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		text := string(raw)
		for _, m := range privateIPv4Re.FindAllStringSubmatch(text, -1) {
			ip := m[1]
			if !genericPrivateIPAllowlist[ip] {
				t.Fatalf("%s contains non-generic private IPv4 literal %q; load from config/env or use RFC 5737 192.0.2.x in offline tests", path, ip)
			}
		}
		for _, re := range secretTokenRes {
			if tok := re.FindString(text); tok != "" {
				t.Fatalf("%s contains potential hardcoded secret/key matching %s", path, re.String())
			}
		}
	}

	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		slash := filepath.ToSlash(path)
		if d.IsDir() {
			switch slash {
			case ".git", "vendor", "dist", "recordings", "web", "web-ui/node_modules":
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(slash, ".go") {
			checkFile(path)
		} else if strings.HasPrefix(slash, "web-ui/src/") && (strings.HasSuffix(slash, ".ts") || strings.HasSuffix(slash, ".tsx")) {
			checkFile(path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("WalkDir error: %v", err)
	}

	cfgSrc, err := os.ReadFile(filepath.Join("internal", "config", "config.go"))
	if err != nil {
		t.Fatalf("read internal/config/config.go: %v", err)
	}
	nonEmptyDefaultPassRe := regexp.MustCompile(`DefaultPassword\s*:\s*"[^"]+"`)
	if nonEmptyDefaultPassRe.Match(cfgSrc) {
		t.Fatalf("internal/config/config.go must keep DefaultPassword empty by default")
	}

	giBytes, err := os.ReadFile(".gitignore")
	if err != nil {
		t.Fatalf("read .gitignore: %v", err)
	}
	gi := string(giBytes)
	for _, entry := range []string{"dist/", "cameras.json", "recordings/"} {
		if !strings.Contains(gi, entry) {
			t.Fatalf(".gitignore must ignore %s", entry)
		}
	}
}

func exprDotName(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		if pkg := exprDotName(e.X); pkg != "" {
			return pkg + "." + e.Sel.Name
		}
		return e.Sel.Name
	default:
		return ""
	}
}

func funcUsesLivePasswordGate(fn *ast.FuncDecl) (hasPassEnv bool, hasSkip bool) {
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		name := exprDotName(call.Fun)
		if name == "os.Getenv" && len(call.Args) == 1 {
			if lit, ok := call.Args[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
				if v, err := strconv.Unquote(lit.Value); err == nil && v == "FOCUS_CAMERA_PASSWORD" {
					hasPassEnv = true
				}
			}
		}
		if name == "t.Skip" || name == "t.Skipf" {
			hasSkip = true
		}
		return true
	})
	return hasPassEnv, hasSkip
}

func TestLiveTestsRequireEnvGate(t *testing.T) {
	testFiles, err := filepath.Glob("*_test.go")
	if err != nil {
		t.Fatalf("glob *_test.go: %v", err)
	}
	fset := token.NewFileSet()
	type parsedFile struct {
		path string
		file *ast.File
	}
	var parsed []parsedFile
	liveGateHelpers := make(map[string]bool)

	for _, tf := range testFiles {
		f, err := parser.ParseFile(fset, tf, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", tf, err)
		}
		parsed = append(parsed, parsedFile{path: tf, file: f})
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil || fn.Recv != nil {
				continue
			}
			hasPass, hasSkip := funcUsesLivePasswordGate(fn)
			if hasPass && hasSkip {
				liveGateHelpers[fn.Name.Name] = true
			}
		}
	}

	for _, pf := range parsed {
		for _, decl := range pf.file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil || fn.Recv != nil || !strings.HasPrefix(fn.Name.Name, "Test") || fn.Name.Name == "TestLiveTestsRequireEnvGate" {
				continue
			}
			isLive := strings.HasPrefix(fn.Name.Name, "TestLive")
			callsGateHelper := false
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				name := exprDotName(call.Fun)
				if name == "discovery.ScanSubnet" || name == "talk.DialTalkSession" {
					isLive = true
				}
				if liveGateHelpers[name] {
					callsGateHelper = true
				}
				return true
			})
			if !isLive {
				continue
			}
			hasPass, hasSkip := funcUsesLivePasswordGate(fn)
			if !callsGateHelper && !(hasPass && hasSkip) {
				t.Fatalf("%s:%s is a live camera test without os.Getenv(\"FOCUS_CAMERA_PASSWORD\") + t.Skip gate", pf.path, fn.Name.Name)
			}
		}
	}
}

func resolveLoopbackPattern(expr ast.Expr, assigns map[string][]ast.Expr) (string, bool) {
	switch e := expr.(type) {
	case *ast.BasicLit:
		if e.Kind != token.STRING {
			return "", false
		}
		val, err := strconv.Unquote(e.Value)
		return val, err == nil
	case *ast.CallExpr:
		if exprDotName(e.Fun) == "fmt.Sprintf" && len(e.Args) >= 1 {
			if lit, ok := e.Args[0].(*ast.BasicLit); ok && lit.Kind == token.STRING {
				val, err := strconv.Unquote(lit.Value)
				return val, err == nil
			}
		}
	case *ast.Ident:
		rhsList := assigns[e.Name]
		if len(rhsList) == 0 {
			return "", false
		}
		for _, rhs := range rhsList {
			val, ok := resolveLoopbackPattern(rhs, assigns)
			if !ok || !strings.HasPrefix(val, "127.0.0.1:") {
				return val, false
			}
		}
		return "127.0.0.1:", true
	}
	return "", false
}

func TestServerLoopbackBindingInvariant(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "main.go", nil, 0)
	if err != nil {
		t.Fatalf("parse main.go: %v", err)
	}
	listenCount := 0
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		assigns := make(map[string][]ast.Expr)
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if as, ok := n.(*ast.AssignStmt); ok {
				for i, lhs := range as.Lhs {
					if id, ok := lhs.(*ast.Ident); ok && i < len(as.Rhs) {
						assigns[id.Name] = append(assigns[id.Name], as.Rhs[i])
					}
				}
			}
			call, ok := n.(*ast.CallExpr)
			if !ok || exprDotName(call.Fun) != "net.Listen" || len(call.Args) < 2 {
				return true
			}
			listenCount++
			val, ok := resolveLoopbackPattern(call.Args[1], assigns)
			if !ok || !strings.HasPrefix(val, "127.0.0.1:") {
				pos := fset.Position(call.Pos())
				t.Fatalf("main.go:%d net.Listen must bind strictly to 127.0.0.1:<port>, got %q", pos.Line, val)
			}
			return true
		})
	}
	if listenCount == 0 {
		t.Fatalf("expected at least one net.Listen call in main.go")
	}
}

func findCallsByName(node ast.Node, target string) []token.Pos {
	var positions []token.Pos
	ast.Inspect(node, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok && exprDotName(call.Fun) == target {
			positions = append(positions, call.Pos())
		}
		return true
	})
	return positions
}

type handlerExitCheck struct {
	exitPos   token.Pos
	enclosing []*ast.FuncLit
}

func collectExitsInHandler(node ast.Node, stack []*ast.FuncLit, out *[]handlerExitCheck) {
	switch n := node.(type) {
	case nil:
		return
	case *ast.FuncLit:
		nextStack := append(append([]*ast.FuncLit(nil), stack...), n)
		collectExitsInHandler(n.Body, nextStack, out)
	case *ast.CallExpr:
		if exprDotName(n.Fun) == "os.Exit" {
			*out = append(*out, handlerExitCheck{
				exitPos:   n.Pos(),
				enclosing: append([]*ast.FuncLit(nil), stack...),
			})
		}
		collectExitsInHandler(n.Fun, stack, out)
		for _, arg := range n.Args {
			collectExitsInHandler(arg, stack, out)
		}
	default:
		ast.Inspect(n, func(child ast.Node) bool {
			if child == n {
				return true
			}
			if fl, ok := child.(*ast.FuncLit); ok {
				collectExitsInHandler(fl, stack, out)
				return false
			}
			if call, ok := child.(*ast.CallExpr); ok {
				collectExitsInHandler(call, stack, out)
				return false
			}
			return true
		})
	}
}

func TestGracefulRecordingFlushInvariant(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "main.go", nil, 0)
	if err != nil {
		t.Fatalf("parse main.go: %v", err)
	}

	upgradeCount := 0
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		callee := exprDotName(call.Fun)

		if callee == "updMgr.StartUpgrade" {
			upgradeCount++
			if len(call.Args) < 1 {
				t.Fatalf("updMgr.StartUpgrade missing callback argument")
			}
			fl, ok := call.Args[0].(*ast.FuncLit)
			if !ok {
				t.Fatalf("updMgr.StartUpgrade callback must be an inline closure calling recMgr.StopAll()")
			}
			if len(findCallsByName(fl.Body, "recMgr.StopAll")) == 0 {
				pos := fset.Position(call.Pos())
				t.Fatalf("main.go:%d updMgr.StartUpgrade callback must call recMgr.StopAll() before replacing executable", pos.Line)
			}
		}

		if callee == "mux.HandleFunc" && len(call.Args) >= 2 {
			handlerLit, ok := call.Args[1].(*ast.FuncLit)
			if !ok {
				return true
			}
			var exits []handlerExitCheck
			collectExitsInHandler(handlerLit, nil, &exits)
			for _, ex := range exits {
				flushedBeforeExit := false
				for idx, scope := range ex.enclosing {
					limitPos := ex.exitPos
					if idx+1 < len(ex.enclosing) {
						limitPos = ex.enclosing[idx+1].Pos()
					}
					for _, stopPos := range findCallsByName(scope.Body, "recMgr.StopAll") {
						if stopPos < limitPos {
							flushedBeforeExit = true
							break
						}
					}
					if flushedBeforeExit {
						break
					}
				}
				if !flushedBeforeExit {
					pos := fset.Position(ex.exitPos)
					t.Fatalf("main.go:%d HTTP handler calls os.Exit without calling recMgr.StopAll() first", pos.Line)
				}
			}
		}
		return true
	})

	if upgradeCount == 0 {
		t.Fatalf("expected at least one updMgr.StartUpgrade call in main.go")
	}
}

func TestDesktopWindowAndContextMenuInvariants(t *testing.T) {
	darwinBytes, err := os.ReadFile("window_darwin.go")
	if err != nil {
		t.Fatalf("read window_darwin.go: %v", err)
	}
	darwin := string(darwinBytes)
	if strings.Contains(darwin, "NSWindowStyleMaskResizable") {
		t.Fatalf("window_darwin.go must not include NSWindowStyleMaskResizable")
	}
	for _, needle := range []string{
		"setMinSize:",
		"setMaxSize:",
		"[self.window setMovable:YES]",
		`getenv("FOCUS_DEBUG")`,
		"developerExtrasEnabled",
		`input, textarea, [contenteditable=\"true\"]`,
	} {
		if !strings.Contains(darwin, needle) {
			t.Fatalf("window_darwin.go missing required desktop invariant: %s", needle)
		}
	}

	winBytes, err := os.ReadFile("window_windows.go")
	if err != nil {
		t.Fatalf("read window_windows.go: %v", err)
	}
	win := string(winBytes)
	for _, needle := range []string{
		`os.Getenv("FOCUS_DEBUG") == "1"`,
		"0x00A1",
		"HTCAPTION",
	} {
		if !strings.Contains(win, needle) {
			t.Fatalf("window_windows.go missing required desktop invariant: %s", needle)
		}
	}

	wv2Path := filepath.Join("vendor", "github.com", "jchv", "go-webview2", "webview.go")
	if wv2Bytes, err := os.ReadFile(wv2Path); err == nil {
		wv2 := string(wv2Bytes)
		for _, needle := range []string{
			"PutAreDefaultContextMenusEnabled(true)",
			"PutAreDevToolsEnabled(options.Debug)",
			"0xF000",
			"0xF030",
		} {
			if !strings.Contains(wv2, needle) {
				t.Fatalf("%s missing required webview2 invariant: %s", wv2Path, needle)
			}
		}
	}

	appTSXBytes, err := os.ReadFile(filepath.Join("web-ui", "src", "App.tsx"))
	if err != nil {
		t.Fatalf("read web-ui/src/App.tsx: %v", err)
	}
	appTSX := string(appTSXBytes)
	for _, needle := range []string{
		`window.addEventListener("contextmenu", onContextMenu, { capture: true })`,
		`input, textarea, [contenteditable="true"]`,
		`onMouseDown={handleHeaderMouseDown}`,
		`"drag"`,
	} {
		if !strings.Contains(appTSX, needle) {
			t.Fatalf("web-ui/src/App.tsx missing required desktop invariant: %s", needle)
		}
	}
}

func extractObjCMethodBody(src, sigPrefix string) string {
	start := strings.Index(src, sigPrefix)
	if start < 0 {
		return ""
	}
	brace := strings.Index(src[start:], "{")
	if brace < 0 {
		return ""
	}
	depth := 0
	for i := start + brace; i < len(src); i++ {
		switch src[i] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return src[start : i+1]
			}
		}
	}
	return ""
}

func TestMultiMonitorInvariants(t *testing.T) {
	darwinBytes, err := os.ReadFile("window_darwin.go")
	if err != nil {
		t.Fatalf("read window_darwin.go: %v", err)
	}
	darwin := string(darwinBytes)

	applyBody := extractObjCMethodBody(darwin, "- (void)applyScreenFrame:")
	if applyBody == "" {
		t.Fatalf("window_darwin.go missing applyScreenFrame: method")
	}
	setFrameIdx := strings.Index(applyBody, "[self.window setFrame:visible display:YES animate:animate];")
	if setFrameIdx < 0 {
		t.Fatalf("applyScreenFrame: missing setFrame:visible display:YES animate:animate")
	}
	before := applyBody[:setFrameIdx]
	after := applyBody[setFrameIdx:]
	if !strings.Contains(before, "setMinSize:") || !strings.Contains(before, "setMaxSize:") {
		t.Fatalf("applyScreenFrame: must relax minSize/maxSize BEFORE setFrame:")
	}
	if !strings.Contains(after, "setMinSize:") || !strings.Contains(after, "setMaxSize:") {
		t.Fatalf("applyScreenFrame: must re-lock minSize/maxSize AFTER setFrame:")
	}

	screenParamBody := extractObjCMethodBody(darwin, "- (void)applicationDidChangeScreenParameters:")
	if screenParamBody == "" {
		t.Fatalf("window_darwin.go missing applicationDidChangeScreenParameters:")
	}
	if !strings.Contains(screenParamBody, "notifyBackend:NO") || strings.Contains(screenParamBody, "notifyBackend:YES") {
		t.Fatalf("applicationDidChangeScreenParameters: must preserve preferred_display_id via notifyBackend:NO")
	}

	moveStart := strings.Index(darwin, "static char* moveMacOSWindowToDisplay(")
	if moveStart < 0 {
		t.Fatalf("window_darwin.go missing moveMacOSWindowToDisplay")
	}
	moveEnd := strings.Index(darwin[moveStart:], "\nstatic ")
	moveBody := darwin[moveStart:]
	if moveEnd > 0 {
		moveBody = darwin[moveStart : moveStart+moveEnd]
	}
	if !strings.Contains(moveBody, "g_appDelegate.preferredDisplayID = targetID;") {
		t.Fatalf("moveMacOSWindowToDisplay must preserve targetID in g_appDelegate.preferredDisplayID when !found")
	}

	wv2Path := filepath.Join("vendor", "github.com", "jchv", "go-webview2", "webview.go")
	if wv2Bytes, err := os.ReadFile(wv2Path); err == nil {
		wv2 := string(wv2Bytes)
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, wv2Path, wv2, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", wv2Path, err)
		}
		var applyMonitorFn *ast.FuncDecl
		var moveToDisplayFn *ast.FuncDecl
		var wmDisplayCase *ast.CaseClause
		ast.Inspect(f, func(n ast.Node) bool {
			if fn, ok := n.(*ast.FuncDecl); ok {
				switch fn.Name.Name {
				case "applyMonitorBounds":
					applyMonitorFn = fn
				case "MoveToDisplay":
					moveToDisplayFn = fn
				}
			}
			if cc, ok := n.(*ast.CaseClause); ok && len(cc.List) == 1 && exprDotName(cc.List[0]) == "w32.WMDisplayChange" {
				wmDisplayCase = cc
			}
			return true
		})
		if applyMonitorFn == nil || applyMonitorFn.Body == nil {
			t.Fatalf("%s missing applyMonitorBounds", wv2Path)
		}
		if moveToDisplayFn == nil || moveToDisplayFn.Body == nil {
			t.Fatalf("%s missing MoveToDisplay", wv2Path)
		}
		preservesOnFallback := false
		ast.Inspect(moveToDisplayFn.Body, func(n ast.Node) bool {
			as, ok := n.(*ast.AssignStmt)
			if !ok || len(as.Lhs) != 1 || len(as.Rhs) != 1 {
				return true
			}
			if exprDotName(as.Lhs[0]) == "w.preferredDisplayID" {
				if call, ok := as.Rhs[0].(*ast.CallExpr); ok && exprDotName(call.Fun) == "normalizeDisplayID" {
					preservesOnFallback = true
				}
			}
			return true
		})
		if !preservesOnFallback {
			t.Fatalf("%s MoveToDisplay must preserve normalizeDisplayID(displayID) in w.preferredDisplayID when !found", wv2Path)
		}
		var minPos, maxPos, setWindowPos token.Pos
		ast.Inspect(applyMonitorFn.Body, func(n ast.Node) bool {
			if as, ok := n.(*ast.AssignStmt); ok {
				for _, lhs := range as.Lhs {
					switch exprDotName(lhs) {
					case "w.minsz":
						if !minPos.IsValid() {
							minPos = as.Pos()
						}
					case "w.maxsz":
						if !maxPos.IsValid() {
							maxPos = as.Pos()
						}
					}
				}
			}
			if call, ok := n.(*ast.CallExpr); ok && exprDotName(call.Fun) == "w32.User32SetWindowPos.Call" {
				setWindowPos = call.Pos()
			}
			return true
		})
		if !minPos.IsValid() || !maxPos.IsValid() || !setWindowPos.IsValid() || minPos > setWindowPos || maxPos > setWindowPos {
			t.Fatalf("%s applyMonitorBounds must update w.minsz and w.maxsz BEFORE User32SetWindowPos", wv2Path)
		}
		if wmDisplayCase == nil {
			t.Fatalf("%s missing case w32.WMDisplayChange", wv2Path)
		}
		foundNonDestructive := false
		for _, stmt := range wmDisplayCase.Body {
			ast.Inspect(stmt, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if ok && exprDotName(call.Fun) == "w.applyMonitorBounds" && len(call.Args) == 2 {
					if id, ok := call.Args[1].(*ast.Ident); ok && id.Name == "false" {
						foundNonDestructive = true
					}
				}
				return true
			})
		}
		if !foundNonDestructive {
			t.Fatalf("%s WMDisplayChange must call w.applyMonitorBounds(target, false) so preferred_display_id is not overwritten", wv2Path)
		}
	}
}

func TestTopHeaderZeroShiftCSS(t *testing.T) {
	cssBytes, err := os.ReadFile(filepath.Join("web-ui", "src", "app.css"))
	if err != nil {
		t.Fatalf("read web-ui/src/app.css: %v", err)
	}
	css := string(cssBytes)

	topHeaderRe := regexp.MustCompile(`(?s)\.top-header\s*\{([^}]*)\}`)
	m := topHeaderRe.FindStringSubmatch(css)
	if len(m) < 2 {
		t.Fatalf("web-ui/src/app.css missing .top-header rule")
	}
	normHeader := strings.Join(strings.Fields(m[1]), " ")
	if !strings.Contains(normHeader, "display: grid;") ||
		!strings.Contains(normHeader, "grid-template-columns: minmax(0, 1fr) auto minmax(0, 1fr);") {
		t.Fatalf(".top-header must use 3-col grid 'minmax(0, 1fr) auto minmax(0, 1fr)', got: %s", normHeader)
	}

	mainNavRe := regexp.MustCompile(`(?s)\.main-nav\s*\{([^}]*)\}`)
	nm := mainNavRe.FindStringSubmatch(css)
	if len(nm) < 2 {
		t.Fatalf("web-ui/src/app.css missing .main-nav rule")
	}
	normNav := strings.Join(strings.Fields(nm[1]), " ")
	if !strings.Contains(normNav, "justify-self: center;") {
		t.Fatalf(".main-nav must set justify-self: center, got: %s", normNav)
	}
}

func TestReleaseScriptInvariants(t *testing.T) {
	scriptPath := filepath.Join("scripts", "build-release.sh")
	info, err := os.Stat(scriptPath)
	if err != nil {
		t.Fatalf("stat %s: %v", scriptPath, err)
	}
	if info.Mode()&0o111 == 0 {
		t.Fatalf("%s must be executable", scriptPath)
	}
	raw, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatalf("read %s: %v", scriptPath, err)
	}
	s := string(raw)
	for _, needle := range []string{
		"-mod=vendor",
		"GOOS=darwin GOARCH=arm64",
		"GOOS=windows GOARCH=amd64",
		"-H=windowsgui",
		"codesign",
	} {
		if !strings.Contains(s, needle) {
			t.Fatalf("%s missing required release invariant: %s", scriptPath, needle)
		}
	}

	if bytes.Contains(raw, []byte("WIN_LDFLAGS")) {
		for _, line := range strings.Split(s, "\n") {
			if strings.Contains(line, "WIN_LDFLAGS=") && (strings.Contains(line, "-s") || strings.Contains(line, "-w")) {
				t.Fatalf("%s Windows WIN_LDFLAGS must NOT strip symbols (-s/-w) to avoid Defender ML false positives", scriptPath)
			}
		}
	}
	for _, line := range strings.Split(s, "\n") {
		if strings.Contains(line, "GOOS=windows") && (strings.Contains(line, " -s") || strings.Contains(line, " -w") || strings.Contains(line, `"-s`) || strings.Contains(line, `"-w`)) {
			t.Fatalf("%s Windows build line must NOT strip symbols (-s/-w): %s", scriptPath, line)
		}
	}

	rmDangerRe := regexp.MustCompile(`rm\s+-[a-zA-Z]*r[a-zA-Z]*f[a-zA-Z]*\s+["']?(?:\$OUT_DIR|\$\{OUT_DIR\}|dist\b)`)
	if rmDangerRe.MatchString(s) {
		t.Fatalf("%s must never rm -rf dist or $OUT_DIR (runtime cameras.json & recordings live there)", scriptPath)
	}
}

func isTestHookIdent(name string) bool {
	return strings.HasSuffix(name, "ForTest") ||
		strings.HasSuffix(name, "TestOnly") ||
		strings.Contains(name, "ForTesting")
}

func TestNoTestHooksInProdGoCode(t *testing.T) {
	fset := token.NewFileSet()
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		slash := filepath.ToSlash(path)
		if d.IsDir() {
			switch slash {
			case ".git", "vendor", "dist", "recordings", "web", "web-ui":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(slash, ".go") || strings.HasSuffix(slash, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.FuncDecl:
				if isTestHookIdent(node.Name.Name) {
					t.Fatalf("%s defines test hook %q in non-test Go code; use unexported seams or interfaces in *_test.go", slash, node.Name.Name)
				}
			case *ast.TypeSpec:
				if isTestHookIdent(node.Name.Name) {
					t.Fatalf("%s defines test-only type %q in non-test Go code", slash, node.Name.Name)
				}
			case *ast.ValueSpec:
				for _, id := range node.Names {
					if isTestHookIdent(id.Name) {
						t.Fatalf("%s defines test-only var/const %q in non-test Go code", slash, id.Name)
					}
				}
			case *ast.Field:
				for _, id := range node.Names {
					if isTestHookIdent(id.Name) {
						t.Fatalf("%s defines test-only struct field %q in non-test Go code", slash, id.Name)
					}
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatalf("WalkDir error: %v", err)
	}
}

func TestSingleRecordingExportCallSite(t *testing.T) {
	var callSites []string
	err := filepath.WalkDir(filepath.Join("web-ui", "src"), func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		slash := filepath.ToSlash(path)
		if !strings.HasSuffix(slash, ".ts") && !strings.HasSuffix(slash, ".tsx") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for idx, line := range strings.Split(string(raw), "\n") {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "*") {
				continue
			}
			if strings.Contains(line, `"/api/recordings/export"`) || strings.Contains(line, `'/api/recordings/export'`) {
				callSites = append(callSites, slash+":"+strconv.Itoa(idx+1))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("WalkDir web-ui/src: %v", err)
	}
	if len(callSites) > 1 {
		t.Fatalf("duplicate /api/recordings/export call sites detected (%v); extract a single shared export helper", callSites)
	}
}
