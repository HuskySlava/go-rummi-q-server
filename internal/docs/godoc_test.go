package docs_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

const repoRoot = "../.."

func TestDocComments(t *testing.T) {
	type pkg struct{ code, commented, testCommented bool }
	packages := make(map[string]*pkg) // by directory
	for _, name := range repoFiles(t, ".go") {
		file, issues := docIssues(t, name, readRepoFile(t, name))
		p := packages[path.Dir(name)]
		if p == nil {
			p = &pkg{}
			packages[path.Dir(name)] = p
		}
		hasComment := strings.TrimSpace(file.Doc.Text()) != ""
		if strings.HasSuffix(name, "_test.go") {
			p.testCommented = p.testCommented || hasComment
			continue
		}
		p.code = true
		p.commented = p.commented || hasComment
		for _, issue := range issues {
			t.Error(issue)
		}
	}

	if len(packages) == 0 {
		t.Fatal("no Go files found")
	}
	for dir, p := range packages {
		// Go doc doesn't show a comment in a test file, so that one only counts for
		// a package with nothing but tests.
		if !p.commented && (p.code || !p.testCommented) {
			t.Errorf("%s: the package has no comment", dir)
		}
	}
}

func TestDocIssues(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []string // the names with an issue
	}{
		{"commented function", "// Do does it.\nfunc Do() {}", nil},
		{"function without a comment", "func Do() {}", []string{"Do"}},
		{"wrong first word", "// This does it.\nfunc Do() {}", []string{"Do"}},
		{"only the start of a word", "// Doing it.\nfunc Do() {}", []string{"Do"}},
		{"only a directive", "//go:noinline\nfunc Do() {}", []string{"Do"}},
		{"unexported function", "func do() {}", nil},

		{"method", "type T struct{}\nfunc (t *T) Do() {}", []string{"T", "Do"}},
		{"method on a generic type", "// T is one.\ntype T[E any] struct{}\nfunc (t *T[E]) Do() {}", []string{"Do"}},
		{"method on an unexported type", "type t struct{}\nfunc (t) Do() {}", nil},

		{"field and interface method", "// T is one.\ntype T interface{ Do() }\n// S is one.\ntype S struct{ F int }", nil},
		{"types in a commented group", "// The types.\ntype (\n\tT int\n)", []string{"T"}},

		{"single constant", "const A = 1", []string{"A"}},
		{"single constant with a wrong word", "// The one.\nconst A = 1", []string{"A"}},
		{"commented group", "// The numbers.\nconst (\n\tA = 1\n\tB = 2\n)", nil},
		{"bare group", "const (\n\tA = 1\n\t// B is two.\n\tB = 2\n\tc = 3\n)", []string{"A"}},
		{"variables", "var A, b, C int", []string{"A", "C"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, issues := docIssues(t, "x.go", []byte("package x\n\n"+tt.src))
			if len(issues) != len(tt.want) {
				t.Fatalf("got issues %q, want one for each of %q", issues, tt.want)
			}
			for i, name := range tt.want {
				if !strings.Contains(issues[i], " "+name+" ") {
					t.Errorf("issue %q is not about %s", issues[i], name)
				}
			}
		})
	}
}

// ## helpers ##

// docIssues parses the source and describes every exported name whose comment is
// missing or doesn't start with the name. For constants and variables in a group,
// a comment on the group is enough.
func docIssues(t *testing.T, name string, src []byte) (*ast.File, []string) {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, name, src, parser.ParseComments)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	var issues []string
	check := func(id *ast.Ident, doc *ast.CommentGroup) {
		if id.IsExported() && !startsWithName(doc.Text(), id.Name) {
			issues = append(issues, fset.Position(id.Pos()).String()+": "+id.Name+" needs a comment that starts with its name")
		}
	}
	for _, decl := range file.Decls {
		switch decl := decl.(type) {
		case *ast.FuncDecl:
			if decl.Recv == nil || ast.IsExported(receiverType(decl.Recv.List[0].Type)) {
				check(decl.Name, decl.Doc)
			}
		case *ast.GenDecl:
			for _, spec := range decl.Specs {
				switch spec := spec.(type) {
				case *ast.TypeSpec:
					doc := spec.Doc
					if !decl.Lparen.IsValid() {
						doc = decl.Doc
					}
					check(spec.Name, doc)
				case *ast.ValueSpec:
					doc := spec.Doc
					if !decl.Lparen.IsValid() {
						doc = decl.Doc
					} else if decl.Doc.Text() != "" {
						continue
					}
					for _, id := range spec.Names {
						check(id, doc)
					}
				}
			}
		}
	}
	return file, issues
}

func startsWithName(doc, name string) bool {
	rest, ok := strings.CutPrefix(doc, name)
	next, _ := utf8.DecodeRuneInString(rest)
	return ok && !unicode.IsLetter(next) && !unicode.IsDigit(next) && next != '_'
}

// receiverType returns the name of the type without its star and parameters.
func receiverType(expr ast.Expr) string {
	switch expr := expr.(type) {
	case *ast.StarExpr:
		return receiverType(expr.X)
	case *ast.ParenExpr:
		return receiverType(expr.X)
	case *ast.IndexExpr:
		return receiverType(expr.X)
	case *ast.IndexListExpr:
		return receiverType(expr.X)
	case *ast.Ident:
		return expr.Name
	}
	return ""
}

// repoFiles returns the files of the repo with the extension, as slash paths from
// its root.
func repoFiles(t *testing.T, ext string) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(repoRoot, func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(repoRoot, file)
		if err != nil {
			return err
		}
		if entry.IsDir() {
			// Hidden folders can hold other worktrees, with files of their own.
			hidden := strings.HasPrefix(rel, ".") && rel != "." && rel != ".github"
			if hidden || slices.Contains([]string{"bin", "tmp"}, rel) {
				return fs.SkipDir
			}
			return nil
		}
		if filepath.Ext(rel) == ext {
			files = append(files, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk the repo: %v", err)
	}
	return files
}

func readRepoFile(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repoRoot, filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	return data
}
