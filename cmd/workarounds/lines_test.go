package main

import (
	"testing"

	"github.com/zh0platform/commons/internal/format"
)

func TestLineLimits(t *testing.T) {
	const workflow = ".github/workflows/ci.yml"
	for _, tc := range []struct {
		name, file, text string
		markers          []string
		findings         []string
	}{
		{"a Dart duration without a note", "lib/a.dart", "const limit = Duration(seconds: 5);\n", nil, []string{"1: limit has no basis"}},
		{"a Dart note above an annotation", "lib/a.dart", "/// measured: x\n@visibleForTesting\nconst limit = Duration(seconds: 5);\n", nil, nil},
		{"a Dart static constant", "lib/a.dart", "class A {\n  static const Duration wait = const Duration(seconds: 1);\n}\n", nil, []string{"2: wait has no basis"}},
		{"a Dart constant in a function", "lib/a.dart", "void f() {\n  const limit = Duration(seconds: 5);\n}\n", nil, nil},
		{"Dart inline bounds", "lib/a.dart", "void f() async {\n  await call().timeout(const Duration(seconds: 5));\n" +
			"  await Future.delayed(Duration(milliseconds: 10)); // derived: x\n  Timer(const Duration(seconds: 1), g);\n" +
			"  final c = Client(readTimeout: Duration(seconds: 3));\n  final d = now.add(const Duration(days: 2));\n}\n", nil,
			[]string{"2: .timeout", "4: Timer", "5: readTimeout:"}},
		{"a Dart multi-line string", "lib/a.dart", "final s = '''\nconst limit = Duration(seconds: 5);\n''';\n", nil, nil},
		{"a marker on the limit's line", "lib/a.dart", "const limit = Duration(seconds: 5); // workaround: a; remove when b\n", []string{"1: a; remove when b"}, nil},
		{"a TypeScript limit with type and as const", "src/a.ts", "export const RETRY_LIMIT: number = 5_000 as const;\n", nil, []string{"1: RETRY_LIMIT has no basis"}},
		{"a TypeScript limit over another constant", "src/a.ts", "const BASE_DELAY = 100; // derived: x\nconst MAX_DELAY = BASE_DELAY * 8\n", nil, []string{"2: MAX_DELAY has no basis"}},
		{"TypeScript names and values that are no limits", "src/a.tsx", "const DISCLOSURE = \"x\";\nconst ADMIN = 1;\nconst OUTBOUND = 2;\nconst X_MS = 5;\nconst X_WAIT = other.value;\n", nil, nil},
		{"one TypeScript comment covers the first", "src/a.ts", "/** measured: x */\nconst A_TIMEOUT = 5;\nconst B_TIMEOUT = 6;\n", nil, []string{"3: B_TIMEOUT has no basis"}},
		{"a Dart bound written in a string", "lib/a.dart", "void f() {\n  print('Timer(Duration(seconds: 1), cb)');\n}\n", nil, nil},
		{"a Dart triple quote in a comment", "lib/a.dart", "// example: '''\nconst wait = Duration(seconds: 1);\n", nil, []string{"2: wait has no basis"}},
		{"a Dart comment leader in a string", "lib/a.dart", "void f() {\n  get('https://x.test').timeout(Duration(seconds: 5));\n}\n", nil, []string{"2: the inline bound of .timeout has no basis"}},
		{"a Dart block comment after code", "lib/a.dart", "void f() {\n  foo(); /* Timer(Duration(seconds: 5), cb) */\n}\nconst limit = Duration(seconds: 5); /* derived: x */\n", nil, nil},
		{"one marker for two bounds on its line", "lib/a.dart", "void f() {\n  a.timeout(Duration(seconds: 1)); b.timeout(Duration(seconds: 2)); // workaround: x; remove when y\n}\n", []string{"2: x; remove when y"}, nil},
		{"a Dart line in a block comment", "lib/a.dart", "/*\nconst oldLimit = Duration(seconds: 5);\n*/\n", nil, nil},
		{"a TypeScript block comment before a line comment", "src/a.ts", "const A_TIMEOUT = 5 /* derived: x */ // ms\nconst B_TIMEOUT = 5 /* x */ // y\n", nil, []string{"2: B_TIMEOUT has no basis"}},
		{"a TypeScript line comment after a block comment", "src/a.ts", "const RETRY_DELAY = 500 /* ms */; // derived: x\n", nil, nil},
		{"a Dart block comment opened inside a string", "lib/a.dart", "const usage = '''\n/* usage\n''';\nconst pollTimeout = Duration(seconds: 5);\n", nil, []string{"4: pollTimeout has no basis"}},
		{"a Dart raw string takes no escape", "lib/a.dart", "void f() {\n  g(r'\\', Timer(Duration(seconds: 1), h));\n  g(r'''\\''', Timer(Duration(seconds: 2), h));\n}\n", nil, []string{"2: Timer", "3: Timer"}},
		{"Dart interpolation is code", "lib/a.dart", "void f() async {\n  print('${m['k']}: ${await g().timeout(Duration(seconds: 1))}');\n}\n", nil, []string{"2: .timeout"}},
		{"a removed Dart block comment leaves a space", "lib/a.dart", "const/* x */wait = Duration(seconds: 1);\n", nil, []string{"1: wait has no basis"}},
		{"a Dart note inside a string", "lib/a.dart", "void f() {\n  g('''\n// derived: x\n''', Timer(Duration(seconds: 1), h));\n}\n", nil, []string{"4: Timer"}},
		{"a Dart doc comment on the limit's line", "lib/a.dart", "const wait = Duration(seconds: 1); /** workaround: a; remove when b */\n", []string{"1: a; remove when b"}, nil},
		{"a Dart marker in a nested block comment", "lib/a.dart", "/*\n * /* nested */\n * workaround: a; remove when b\n */\nconst wait = Duration(seconds: 1);\n", []string{"3: a; remove when b"}, nil},
		{"a Dart marker inside a string", "lib/a.dart", "const help = '''\n// workaround: broken\n''';\n", nil, nil},
		{"a Dart note in a block comment above", "lib/a.dart", "/*\n * derived: x\n */\nconst wait = Duration(seconds: 1);\n", nil, nil},
		{"a TypeScript line in a block comment", "src/a.ts", "/*\nconst X_WAIT = 5;\n*/\n", nil, nil},
		{"a TypeScript watchdog with sign and parentheses", "src/a.ts", "const WATCHDOG = 30_000;\nconst X_WAIT = -(5e3); /* derived: x */\n", nil, []string{"1: WATCHDOG has no basis"}},
		{"a TypeScript limit marked as a workaround", "src/a.ts", "// workaround: a; remove when b\nconst X_WAIT = 5;\n", []string{"1: a; remove when b"}, nil},
		{"a workflow limit marked as a workaround", workflow, "jobs:\n  a:\n    # workaround: a; remove when b\n    timeout-minutes: 30\n", []string{"3: a; remove when b"}, nil},
		{"a TypeScript test file", "src/a.test.ts", "const X_WAIT = 5;\n", nil, nil},
		{"workflow timeouts", workflow, "jobs:\n  a:\n    # measured: 2m24s max\n    timeout-minutes: 30\n  b:\n    timeout-minutes: 3\n    steps:\n      - timeout-minutes: 2 # derived: x\n      - timeout-minutes: ${{ inputs.t }}\n      - timeout-minutes: # nothing\n      - timeout-minutes: '${{ inputs.u }}'\n      - timeout-minutes: ' ${{ inputs.v }}'\n      - timeout-minutes: \" \"\n", nil, []string{"6: timeout-minutes has no basis"}},
		{"a workflow note in prose", workflow, "# Measured 2026-11-24, cold: 2m\ntimeout-minutes: 30\n", nil, []string{"2: note is"}},
		{"YAML outside the workflow folder", ".github/workflows/sub/x.yml", "timeout-minutes: 30\n", nil, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			found := textMarkers(tc.file, tc.text, nil)
			checkListed(t, found.markers, found.problems, tc.markers, tc.findings)
		})
	}
	if found := textMarkers("src/a.ts", "// choice: design, a poll needs a period\nconst POLL_TIMEOUT = 5;\n", nil); found.choices != 1 || len(found.problems) != 0 {
		t.Errorf("a TypeScript choice = %d choices, findings %v; want 1, none", found.choices, found.problems)
	}
}

func TestTypeScriptTestFiles(t *testing.T) {
	declared, problems := format.ParseDeclaration([]format.Line{{Number: 2, Text: "files journey: web/**/*.ts"}, {Number: 3, Text: "files journey: !web/lib/**"}})
	if len(problems) > 0 {
		t.Fatal(problems)
	}
	for file, want := range map[string]bool{
		"src/a.spec.tsx": true, "src/__tests__/a.ts": true, "e2e/a.ts": true, "web/thread.perf.ts": true,
		"web/lib/a.ts": false, "src/a.ts": false, "src/latest/a.ts": false,
	} {
		if got := typeScriptTest(file, declared.FileLines); got != want {
			t.Errorf("typeScriptTest(%s) = %v, want %v", file, got, want)
		}
	}
}
