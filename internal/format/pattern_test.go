package format

import (
	"strings"
	"testing"
)

func TestPatternMatches(t *testing.T) {
	cases := []struct {
		pattern, path string
		want          bool
	}{
		{"scripts/check-*.sh", "scripts/check-ci-form.sh", true},
		{"scripts/check-*.sh", "scripts/sub/check-a.sh", false},
		{"scripts/check-allowlists.sh", "scripts/check-allowlists.sh", true},
		{"a/?.go", "a/b.go", true},
		{"a/?.go", "a/bc.go", false},
		{"**/*_test.dart", "x_test.dart", true},
		{"test/**/*_test.dart", "test/a_test.dart", true},
		{"test/**/*_test.dart", "test/a/b/c_test.dart", true},
		{"test/guards/**", "test/guards/a_test.dart", true},
		{"test/guards/**", "test/guards/x/a_test.dart", true},
		{"test/guards/**", "test/guards", false},
		{"**/*.test.{ts,tsx}", "src/a.test.tsx", true},
		{"**/*.test.{ts,tsx}", "src/a.test.js", false},
		{"{src,platform/web}/*.ts", "platform/web/a.ts", true},
		{"{a,b}/{c,d}.sh", "b/d.sh", true},
		{"app/[id]/*.tsx", "app/[id]/page.tsx", true},
		{"app/[id]/*.tsx", "app/i/page.tsx", false},
		{"Scripts/*.sh", "scripts/a.sh", false},
		{"*", "a/b", false},
		{"src/*b*c.ts", "src/abxbyc.ts", true},
		{"src/*b*c.ts", "src/abxbyd.ts", false},
	}
	for _, tc := range cases {
		p, err := CompilePattern(tc.pattern)
		if err != nil {
			t.Fatalf("compilePattern(%q) = %v", tc.pattern, err)
		}
		if got := p.Matches(tc.path); got != tc.want {
			t.Errorf("compilePattern(%q).matches(%q) = %v, want %v", tc.pattern, tc.path, got, tc.want)
		}
	}
}

func TestPatternRejected(t *testing.T) {
	cases := []struct{ pattern, want string }{
		{"", "empty"},
		{"/scripts/*.sh", "leading or trailing /"},
		{"scripts/", "leading or trailing /"},
		{"a//b", "empty folder"},
		{"a/./b", "`.` or `..`"},
		{"a/../b", "`.` or `..`"},
		{"a/**b/c", "`**` stands alone"},
		{"a/{b}", "two alternatives"},
		{"a/{b,}", "empty alternative"},
		{"a/{b,{c,d}}", "nested"},
		{"a/{b,c", "without its partner"},
		{"a/b,c}", "without its partner"},
		{"a/{b/,c}/d", "empty folder"},
		{"{a,b}{a,b}{a,b}{a,b}{a,b}{a,b}{a,b}", "more than 64"},
	}
	for _, tc := range cases {
		_, err := CompilePattern(tc.pattern)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("compilePattern(%q) = %v, want an error naming %q", tc.pattern, err, tc.want)
		}
	}
}
