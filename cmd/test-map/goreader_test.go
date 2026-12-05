package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/zh0platform/commons/internal/format"
)

// The rules mirror the Go tool's own (cmd/go/internal/load/test.go: isTest, isTestFunc, checkTestFunc).
func TestGoTestFunctions(t *testing.T) {
	src := `package p

import (
	"testing"
	other "example.com/t"
)

type s struct{}

func Test(t *testing.T)                    {}
func Test_x(t *testing.T)                  {}
func TestÄ(t *testing.T)                   {}
func TestUnnamed(*testing.T)               {}
func TestOther(t *other.T)                 {}
func TestMain(t *testing.T)                {}
func FuzzParse(f *testing.F)               {}
func Testfoo(t *testing.T)                 {}
func Testäx(t *testing.T)                  {}
func (s) TestMethod(t *testing.T)          {}
func TestGeneric[T any](t *testing.T)      {}
func TestTwo(a, b *testing.T)              {}
func TestTwoFields(a *testing.T, b int)    {}
func TestResult(t *testing.T) error        { return nil }
func TestValue(t testing.T)                {}
func FuzzWrong(t *testing.T)               {}
func BenchmarkX(b *testing.B)              {}
func ExampleX()                            {}
`
	got, err := goTests("p/p_test.go", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Test", "Test_x", "TestÄ", "TestUnnamed", "TestOther", "TestMain", "FuzzParse"}
	if !slices.Equal(got, want) {
		t.Errorf("goTests = %v, want %v", got, want)
	}
}

func TestGoTestMainWithM(t *testing.T) {
	got, err := goTests("p_test.go", []byte("package p\nimport \"testing\"\nfunc TestMain(m *testing.M) {}\n"))
	if err != nil || len(got) != 0 {
		t.Errorf("goTests(TestMain(*testing.M)) = %v, %v, want no tests", got, err)
	}
}

func TestGoFileThatDoesNotParse(t *testing.T) {
	_, err := goTests("p/broken_test.go", []byte("package p\nfunc TestX(t *testing.T) {\n"))
	if err == nil || !strings.Contains(err.Error(), "p/broken_test.go:2") {
		t.Errorf("goTests(broken) = %v, want an error with the file and line", err)
	}
}

func TestGoTestFiles(t *testing.T) {
	cases := map[string]bool{
		"a_test.go":                  true,
		"internal/x/y_test.go":       true,
		"a.go":                       false,
		"testdata/a_test.go":         false,
		"x/testdata/y/a_test.go":     false,
		"vendor/m/a_test.go":         false,
		".hidden/a_test.go":          false,
		"x/_old/a_test.go":           false,
		"x/_disabled_test.go":        false,
		"x/.a_test.go":               false,
		"x/testdatax/a_test.go":      true,
		"internal/vendors/a_test.go": true,
	}
	for path, want := range cases {
		if got := isGoTestFile(path); got != want {
			t.Errorf("isGoTestFile(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestGoPlacement(t *testing.T) {
	lines := []format.GoLine{
		{Level: "unit"},
		{Level: "database", Tags: []string{"database"}},
		{Level: "model", Tags: []string{"model", "database"}},
		{Level: "protected", Tags: []string{"e2e", "protected"}},
		{Level: "race", Tags: []string{"race"}},
	}
	cases := []struct {
		name, path, head, want string
	}{
		{"untagged", "a_test.go", "", "unit"},
		{"one tag", "a_test.go", "//go:build database\n\n", "database"},
		{"either suite", "a_test.go", "//go:build database || int\n\n", "database"},
		{"both tags", "a_test.go", "//go:build model && database\n\n", "model"},
		{"protected end to end", "a_test.go", "//go:build e2e && protected\n\n", "protected"},
		{"old form only", "a_test.go", "// +build database\n\n", "database"},
		{"race is a tag", "a_test.go", "//go:build race\n\n", "race"},
		{"after the package clause", "a_test.go", "package p\n//go:build database\n", "unit"},
		{"linux suffix", "a_linux_test.go", "", "unit"},
		{"other platform", "a_test.go", "//go:build windows\n\n", ""},
		{"other platform suffix", "a_windows_test.go", "", ""},
		{"cgo", "a_test.go", "//go:build cgo\n\n", ""},
		{"ignore", "a_test.go", "//go:build ignore\n\n", ""},
		{"host feature tag", "a_test.go", "//go:build arm64.v8.0\n\n", ""},
		{"no suite builds it", "a_test.go", "//go:build int\n\n", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := tc.head
			if !strings.Contains(src, "package") {
				src += "package p\n"
			}
			got, err := goLevel(lines, "x/"+tc.path, []byte(src))
			if err != nil || got != tc.want {
				t.Errorf("goLevel(%q) = %q, %v, want %q", tc.head, got, err, tc.want)
			}
		})
	}
}

func TestGoPlacementOfABrokenConstraint(t *testing.T) {
	_, err := goLevel([]format.GoLine{{Level: "unit"}}, "x/a_test.go", []byte("//go:build database &&\n\npackage p\n"))
	if err == nil || !strings.Contains(err.Error(), "//go:build") {
		t.Errorf("goLevel(broken constraint) = %v, want the constraint's parse error", err)
	}
}
