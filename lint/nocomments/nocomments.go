package nocomments

import (
	"go/ast"
	"strings"

	"github.com/golangci/plugin-module-register/register"
	"golang.org/x/tools/go/analysis"
)

func init() {
	register.Plugin("nocomments", New)
}

type plugin struct{}

func New(any) (register.LinterPlugin, error) {
	return plugin{}, nil
}

func (plugin) BuildAnalyzers() ([]*analysis.Analyzer, error) {
	return []*analysis.Analyzer{Analyzer}, nil
}

func (plugin) GetLoadMode() string {
	return register.LoadModeSyntax
}

var Analyzer = &analysis.Analyzer{
	Name: "nocomments",
	Doc:  "reports every comment that is not a compiler directive",
	Run:  run,
}

func run(pass *analysis.Pass) (any, error) {
	for _, file := range pass.Files {
		for _, group := range file.Comments {
			for _, comment := range group.List {
				if !isDirective(comment.Text) {
					pass.Reportf(comment.Pos(), "comment not allowed: rename, extract or restructure instead")
				}
			}
		}
	}
	return nil, nil
}

func isDirective(text string) bool {
	if directive, ok := ast.ParseDirective(0, text); ok {
		return directive.Tool != "nolint"
	}
	for _, prefix := range []string{"//line ", "//export ", "//extern "} {
		if strings.HasPrefix(text, prefix) {
			return true
		}
	}
	return false
}
