package pqtls

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// plants maps each file under testdata/plants to the findings it must give; a look-alike maps to none.
var plants = map[string][]want{
	"name/go.mod":              {{"name/go.mod", 5, ruleName}},
	"Dockerfile":               {{"Dockerfile", 2, ruleName}},
	"compose/compose.yaml":     {{"compose/compose.yaml", 4, ruleName}},
	".github/workflows/ci.yml": {{".github/workflows/ci.yml", 2, ruleName}},
	"Makefile":                 {{"Makefile", 2, ruleName}},
	"make/run.mk":              {{"make/run.mk", 1, ruleName}},
	"scripts/run.sh":           {{"scripts/run.sh", 2, ruleName}},
	".env.example":             {{".env.example", 1, ruleName}},
	"capacity/app.env":         {{"capacity/app.env", 1, ruleName}},
	"code/debug.go":            {{"code/debug.go", 1, ruleName}},

	"default-line/go.mod":  {{"default-line/go.mod", 5, ruleDefault}},
	"default-block/go.mod": {{"default-block/go.mod", 6, ruleDefault}},
	"code/default.go":      {{"code/default.go", 1, ruleDefault}},
	"scripts/two.sh":       {{"scripts/two.sh", 1, ruleDefault}},
	"default-new/go.mod":   nil,
	"scripts/huge.sh":      nil,

	"go-old/go.mod":     {{"go-old/go.mod", 3, ruleGoLine}},
	"go-none/go.mod":    {{"go-none/go.mod", 0, ruleNoGoLine}},
	"go-work/go.work":   {{"go-work/go.work", 1, ruleGoLine}},
	"go-garbled/go.mod": {{"go-garbled/go.mod", 3, ruleGoLine}},
	"go-new/go.mod":     nil,
	"go-rc/go.mod":      nil,

	"code/curves.go":     {{"code/curves.go", 5, ruleCurves}},
	"code/set.go":        {{"code/set.go", 5, ruleCurves}},
	"code/floor_test.go": {{"code/floor_test.go", 5, ruleNoFloor}},
	"code/renamed.go":    {{"code/renamed.go", 5, ruleNoFloor}},
	"code/dot.go":        {{"code/dot.go", 5, ruleNoFloor}},
	"code/v11.go":        {{"code/v11.go", 5, ruleMinVersion}},
	"code/assign.go":     {{"code/assign.go", 6, ruleMinVersion}, {"code/assign.go", 7, ruleMinVersion}},
	"code/max.go":        {{"code/max.go", 5, ruleMaxVersion}, {"code/max.go", 8, ruleMaxVersion}, {"code/max.go", 9, ruleMaxVersion}},
	"code/broken.go":     {{"code/broken.go", 3, ruleParse}},
	"code/fine.go":       nil,
	"code/fine_test.go":  nil,
}

func TestEachPlantGivesItsFindingAndNoLookAlikeIsReported(t *testing.T) {
	root := filepath.Join("testdata", "plants")
	seen := map[string]bool{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		name := filepath.ToSlash(strings.TrimPrefix(path, root+string(filepath.Separator)))
		seen[name] = true
		want, listed := plants[name]
		if !listed {
			t.Errorf("%s has no entry in the plant table", name)
			return nil
		}
		content, err := os.ReadFile(path) //nolint:gosec // the package's own plants
		if err != nil {
			return err
		}
		if got := project(judge(name, content)); !slices.Equal(got, want) {
			t.Errorf("%s: got %v, want %v", name, got, want)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for name := range plants {
		if !seen[name] {
			t.Errorf("the plant %s is missing from %s", name, root)
		}
	}
}

func TestALineLongerThanAnyScannerBufferIsReadToItsEnd(t *testing.T) {
	content := strings.Repeat("x", 1<<17) + " GODEBUG=tlsmlkem=0 default=go1.20\n"
	want := []want{{"long.sh", 1, ruleName}, {"long.sh", 1, ruleDefault}}
	if got := project(judge("long.sh", []byte(content))); !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

// want is a finding as the tests pin it: where, and which rule, without the rule's wording.
type want struct {
	path string
	line int
	rule rule
}

func (w want) String() string { return fmt.Sprintf("%s:%d:%d", w.path, w.line, w.rule) }

func project(found []finding) []want {
	var projected []want
	for _, f := range found {
		projected = append(projected, want{f.path, f.line, f.rule})
	}
	return projected
}
