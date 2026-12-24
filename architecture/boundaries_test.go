package architecture

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const module = "github.com/luogangan7-lgtm/route-panel"

var contexts = []string{"subscriptions", "routing", "control", "telemetry", "measurement"}

func owner(name string) (context, layer string) {
	p := strings.Split(name, "/")
	if len(p) >= 4 && p[0] == "internal" && slices.Contains(contexts, p[1]) && slices.Contains([]string{"domain", "application", "adapters"}, p[2]) {
		return p[1], p[2]
	}
	if len(p) == 3 && p[0] == "cmd" && p[1] == "routepanel" {
		return "composition", "cmd"
	}
	if len(p) == 2 && p[0] == "architecture" && strings.HasSuffix(name, "_test.go") {
		return "checks", "test"
	}
	return "", ""
}

func policy(file, dep string) string {
	ctx, layer := owner(file)
	if layer == "" {
		return "HEX-COVERAGE"
	}
	if dep == "database/sql" || strings.HasPrefix(dep, "database/sql/") || strings.Contains(dep, "sqlite") {
		return "HEX-WRITER"
	}
	if dep == "." || dep == ".." || strings.HasPrefix(dep, "./") || strings.HasPrefix(dep, "../") {
		return "HEX-COVERAGE"
	}
	if layer == "test" {
		return ""
	}
	if strings.HasPrefix(dep, module+"/") {
		other, to := owner(strings.TrimPrefix(dep, module+"/") + "/source.go")
		if other == "" || to == "cmd" || to == "test" {
			return "HEX-COVERAGE"
		}
		if layer == "cmd" {
			return ""
		}
		if ctx != other {
			return "HEX-CONTEXT"
		}
		if !(to == layer || to == "domain" || layer == "adapters" && to == "application") {
			return "HEX-LAYER"
		}
		return ""
	}
	if layer == "domain" || layer == "application" {
		if strings.HasSuffix(file, "_test.go") && dep == "testing" {
			return ""
		}
		if !slices.Contains([]string{"errors", "math", "math/bits", "slices", "strings", "time"}, dep) {
			return "HEX-LAYER"
		}
	}
	return ""
}

func inspectGo(name string, src []byte) error {
	_, layer := owner(name)
	if layer == "" {
		return fmt.Errorf("HEX-COVERAGE: unowned source")
	}
	f, err := parser.ParseFile(token.NewFileSet(), name, src, 0)
	if err != nil {
		return err
	}
	for _, imp := range f.Imports {
		dep, err := strconv.Unquote(imp.Path.Value)
		if err != nil {
			return err
		}
		if rule := policy(name, dep); rule != "" {
			return fmt.Errorf("%s: import %q", rule, dep)
		}
		if dep != "time" || (layer != "domain" && layer != "application") {
			continue
		}
		alias := "time"
		if imp.Name != nil {
			alias = imp.Name.Name
		}
		if alias == "." || alias == "_" {
			return fmt.Errorf("HEX-LAYER: unnamed time import")
		}
		allowed := []string{"Duration", "Nanosecond", "Microsecond", "Millisecond", "Second", "Minute", "Hour"}
		var violation error
		ast.Inspect(f, func(n ast.Node) bool {
			if s, ok := n.(*ast.SelectorExpr); ok {
				if id, ok := s.X.(*ast.Ident); ok && id.Name == alias && !slices.Contains(allowed, s.Sel.Name) {
					violation = fmt.Errorf("HEX-LAYER: clock access time.%s", s.Sel.Name)
				}
			}
			return violation == nil
		})
		if violation != nil {
			return violation
		}
	}
	return nil
}

func TestArchitecture(t *testing.T) {
	tree := os.DirFS("..")
	mod, err := fs.ReadFile(tree, "go.mod")
	if err != nil || !strings.HasPrefix(string(mod), "module "+module+"\n") {
		t.Fatal("HEX-COVERAGE: unexpected module")
	}
	for _, ctx := range contexts {
		b, err := fs.ReadFile(tree, "internal/"+ctx+"/CONTRACT.md")
		if err != nil || len(b) == 0 {
			t.Errorf("HEX-COVERAGE: missing %s contract", ctx)
		}
	}
	err = fs.WalkDir(tree, ".", func(n string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if n == ".git" || n == ".workbuddy" || d.Name() == "__pycache__" {
				return fs.SkipDir
			}
			return nil
		}
		if n == ".git" || d.Name() == ".DS_Store" {
			return nil
		}
		if !d.Type().IsRegular() {
			t.Errorf("HEX-COVERAGE: unexpected file type %s", n)
			return nil
		}
		switch strings.ToLower(path.Ext(n)) {
		case ".go":
			src, err := fs.ReadFile(tree, n)
			if err != nil {
				return err
			}
			if err := inspectGo(n, src); err != nil {
				t.Errorf("%s: %v", n, err)
			}
		case ".sql", ".sqlite", ".sqlite3", ".db":
			t.Errorf("HEX-WRITER: no storage owner declared for %s", n)
		default:
			if path.Dir(n) == "scripts/merlin" && slices.Contains([]string{
				"package.py", "standalone.py", "cold-start.sh", "verify_standalone.py", "pair.cjs", "verify.py", "install.sh", "verify.sh", "uninstall_routepanel.sh", "routepanel_read.sh", "icon-routepanel.png",
				"center.py", "center.html", "center.css", "center.js", "center-parity.js", "center.test.cjs", "center-loader.sh", "routepanel_center.sh", "routepanel_boot.sh", "routepanel_firewall.sh",
			}, path.Base(n)) {
				return nil
			}
			if path.Dir(n) == "internal/telemetry/adapters/dashboard" && slices.Contains([]string{
				"index.html", "dashboard.css", "readings.js", "dashboard.js", "live.js", "readings.test.cjs",
			}, path.Base(n)) {
				return nil
			}
			if strings.HasPrefix(n, "docs/") && slices.Contains([]string{".md", ".json", ".png"}, path.Ext(n)) {
				return nil
			}
			if slices.Contains([]string{"README.md", "CHANGELOG.md", "AGENTS.md", ".gitignore", "go.mod", "go.sum", "scripts/dev/verify", "scripts/dev/verify-takeover.sh", "scripts/dev/verify-armv7-panel.sh", "scripts/dev/asus-map.cjs", ".github/workflows/verify.yml"}, n) {
				return nil
			}
			if p := strings.Split(n, "/"); len(p) == 3 && p[0] == "internal" && slices.Contains(contexts, p[1]) && p[2] == "CONTRACT.md" {
				return nil
			}
			t.Errorf("HEX-COVERAGE: unassigned path %s", n)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestBoundaryCounterexamples(t *testing.T) {
	const file = "internal/routing/domain/draft.go"
	for _, tc := range []struct{ name, source, want string }{
		{file, "import x \"" + module + "/internal/control/domain\"", "HEX-CONTEXT"},
		{file, "import _ \"" + module + "/internal/routing/adapters\"", "HEX-LAYER"},
		{file, "import \"net/http\"", "HEX-LAYER"},
		{file, "import tick \"time\"\nvar _ = tick.Now", "HEX-LAYER"},
		{file, "import \"database/sql\"", "HEX-WRITER"},
		{"internal/unowned/domain/a.go", "", "HEX-COVERAGE"},
		{"internal/routing/application/a.go", "import \"" + module + "/internal/routing/domain\"", ""},
	} {
		err := inspectGo(tc.name, []byte("//go:build ignored\n\npackage draft\n"+tc.source))
		if (err == nil) != (tc.want == "") || err != nil && !strings.HasPrefix(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %q", tc.source, err, tc.want)
		}
	}
}
