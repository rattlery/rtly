package agent

import (
	"context"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

type sent struct{ agent string }

func (s *sent) RoundTrip(req *http.Request) (*http.Response, error) {
	s.agent = req.Header.Get("User-Agent")

	return &http.Response{Body: http.NoBody}, nil //nolint:exhaustruct_v5 // only the body is read
}

func userAgent(t *testing.T, url string) string {
	t.Helper()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}

	got := new(sent)

	resp, err := Client(got).Do(req)
	if err != nil {
		t.Fatal(err)
	}

	err = resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}

	return got.agent
}

func TestUserAgent(t *testing.T) {
	t.Setenv("RTLY_NO_STATS", "")
	t.Setenv("DO_NOT_TRACK", "")
	t.Setenv("GITHUB_ACTIONS", "true")
	Start("rtly", "v0.12.0", "publish")

	full := userAgent(t, "https://api.rattlery.dev/v0/publish")
	shape := regexp.MustCompile(
		`^rtly/0\.12\.0 \([a-z0-9]+; [a-z0-9]+; [a-z0-9._ -]{1,40}; ci=github; cmd=publish\)$`)

	if !shape.MatchString(full) || len(full) > 200 || strings.Contains(full, unknown) {
		t.Errorf("publish in GitHub Actions: %q", full)
	}

	for _, other := range []string{
		"https://github.com/rattlery/rtly/releases/latest",
		"https://hub.example.com/v0/publish",
		"https://api.rattlery.dev.example.com/",
	} {
		if got := userAgent(t, other); got != "rtly/0.12.0" {
			t.Errorf("%s: %q", other, got)
		}
	}

	for _, off := range []string{"DO_NOT_TRACK", "RTLY_NO_STATS"} {
		t.Run(off, func(t *testing.T) {
			t.Setenv(off, "true")
			Start("rtly", "0.12.0", "fetch")

			if got := userAgent(t, "https://files.rattlery.com/x"); got != "rtly/0.12.0" {
				t.Errorf("%s=true: %q", off, got)
			}
		})
	}
}

func TestOSName(t *testing.T) {
	t.Parallel()

	for got, want := range map[string]string{
		linuxName("NAME=\"Ubuntu\"\nVERSION_ID=\"24.04\"\nID=ubuntu\n"): "ubuntu 24.04",
		linuxName("ID=arch\n"):  "arch",
		linuxName(""):           anyLinux,
		linuxName("ID=\" \"\n"): anyLinux,
		linuxName("ID=acme-bank\nVERSION_ID=lap-0042.jsmith\n"):         anyLinux,
		linuxName("ID=debian\nVERSION_ID=lap-0042.jsmith\n"):            "debian",
		linuxName("ID=\"opensuse-leap\"\nVERSION_ID=\"15.6\"\n"):        "opensuse 15.6",
		windowsName(10, 19045, workstation):                             "windows 10",
		windowsName(6, 9600, workstation):                               "windows 6",
		windowsName(10, 26100, workstation):                             "windows 11",
		windowsName(10, 20348, 3):                                       "windows server 2022",
		windowsName(10, 26100, 3):                                       "windows server 2025",
		windowsName(10, 29000, 3):                                       "windows server 29000",
		clean(" "):                                                      unknown,
		macName("<key>ProductVersion</key>\n\t<string>15.2</string>\n"): "macos 15",
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestOffValues(t *testing.T) {
	t.Parallel()

	for value, want := range map[string]string{
		"": nothing, "0": nothing, "false": nothing, "False": nothing, "1": "other", "true": "other",
	} {
		got := ciName(func(key string) string {
			if key == "CI" {
				return value
			}

			return ""
		})
		if got != want {
			t.Errorf("CI=%q: %q", value, got)
		}
	}
}

func TestSlowLookupSendsTheShortForm(t *testing.T) {
	t.Setenv("RTLY_NO_STATS", "0")
	t.Setenv("DO_NOT_TRACK", "False")

	synctest.Test(t, func(t *testing.T) {
		who := newIdentity("rtly", "0.12.0", "fetch", func() string {
			time.Sleep(time.Hour)

			return "slow 1"
		})

		ctx, cancel := context.WithTimeout(t.Context(), maxWait/2)
		defer cancel()

		start := time.Now()
		first, took := who.facts(ctx.Done()), time.Since(start)
		second := who.facts(t.Context().Done())

		if first != who.short || took != maxWait/2 || second != who.short ||
			time.Since(start) != maxWait {
			t.Error(first, took, second, time.Since(start))
		}

		time.Sleep(time.Hour)

		if got := who.facts(t.Context().Done()); !strings.Contains(got, "; slow 1; ") {
			t.Error(got)
		}
	})
}

// A request made with any other client goes out without the User-Agent.
func TestEveryClientComesFromHere(t *testing.T) {
	t.Parallel()

	files := token.NewFileSet()

	err := filepath.WalkDir("../..", func(path string, entry fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case entry.IsDir() && entry.Name() == "agent":
			return filepath.SkipDir
		case !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go"):
			return nil
		}

		tree, err := parser.ParseFile(files, path, nil, 0)
		if err != nil {
			return fmt.Errorf("parse: %w", err)
		}

		ast.Inspect(tree, func(node ast.Node) bool {
			if ownClient(node) {
				t.Errorf("%s: use agent.Client", files.Position(node.Pos()))
			}

			return true
		})

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func ownClient(node ast.Node) bool {
	switch node := node.(type) {
	case *ast.CompositeLit:
		return isHTTP(node.Type, "Client")
	case *ast.CallExpr:
		name, isIdent := node.Fun.(*ast.Ident)

		return isIdent && name.Name == "new" && isHTTP(node.Args[0], "Client")
	case *ast.SelectorExpr:
		return slices.ContainsFunc(
			[]string{"DefaultClient", "Get", "Head", "Post", "PostForm"},
			func(name string) bool { return isHTTP(node, name) },
		)
	default:
		return false
	}
}

func isHTTP(expr ast.Expr, name string) bool {
	selector, isSelector := expr.(*ast.SelectorExpr)
	if !isSelector || selector.Sel.Name != name {
		return false
	}

	pkg, isIdent := selector.X.(*ast.Ident)

	return isIdent && pkg.Name == "http"
}
