package commentpolicy

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var allowedComment = regexp.MustCompile(`^(?:go:|nolint|line |export |\+build|Code generated )`)

func isAllowedComment(text string) bool {
	text = strings.TrimPrefix(text, "//")
	text = strings.TrimPrefix(text, "/*")
	text = strings.TrimSuffix(text, "*/")
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(strings.TrimLeft(line, "* "))
		if allowedComment.MatchString(line) {
			return true
		}
	}
	return false
}

func TestNoSourceComments(t *testing.T) {
	for _, dir := range []string{"cmd", "internal"} {
		root := filepath.Join("..", "..", dir)
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
				return err
			}
			fset := token.NewFileSet()
			f, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
			if err != nil {
				t.Fatalf("%s: %v", path, err)
			}
			for _, cg := range f.Comments {
				for _, c := range cg.List {
					if !isAllowedComment(c.Text) {
						t.Errorf("%s: remove comment %q", fset.Position(c.Slash), c.Text)
					}
				}
			}
			return nil
		})
		if err != nil && !strings.Contains(err.Error(), "no such file") {
			t.Fatal(err)
		}
	}
}
