package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"

	"github.com/ehzyil/connect-hub/internal/workeripc"
)

// captureAliasSource is the worker-side reference implementation for capture
// DNS aliases. The Hub cannot import it (separate Go module), so the build
// compares the two contract values instead of letting them drift silently.
const captureAliasSource = "internal/desktop/capture_alias.go"

// verifyCaptureAliasContract checks the pinned kernel's alias lifetime and
// per-answer batch limit against the Hub contract constants.
func verifyCaptureAliasContract(workerRoot string) error {
	f, err := parser.ParseFile(token.NewFileSet(), filepath.Join(workerRoot, captureAliasSource), nil, 0)
	if err != nil {
		return fmt.Errorf("capture alias contract: %w", err)
	}
	ttl, batch := -1, -1
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.GenDecl:
			if x.Tok != token.CONST {
				return true
			}
			for _, spec := range x.Specs {
				values, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for i, name := range values.Names {
					if name.Name != "maxAliasTTL" || i >= len(values.Values) {
						continue
					}
					if lit, ok := values.Values[i].(*ast.BasicLit); ok && lit.Kind == token.INT {
						if value, err := strconv.Atoi(lit.Value); err == nil {
							ttl = value
						}
					}
				}
			}
		case *ast.BinaryExpr:
			if x.Op != token.GTR {
				return true
			}
			call, ok := x.X.(*ast.CallExpr)
			if !ok {
				return true
			}
			if fn, ok := call.Fun.(*ast.Ident); !ok || fn.Name != "len" || len(call.Args) != 1 {
				return true
			}
			if arg, ok := call.Args[0].(*ast.Ident); !ok || arg.Name != "addresses" {
				return true
			}
			if lit, ok := x.Y.(*ast.BasicLit); ok && lit.Kind == token.INT {
				if value, err := strconv.Atoi(lit.Value); err == nil && value > batch {
					// Ignore small guards such as len(addresses) > 1 and keep
					// the published batch cap.
					batch = value
				}
			}
		}
		return true
	})
	if ttl != workeripc.MaxCaptureAliasTTL {
		return fmt.Errorf("capture alias contract: worker maxAliasTTL=%d, Hub MaxCaptureAliasTTL=%d", ttl, workeripc.MaxCaptureAliasTTL)
	}
	if batch != workeripc.MaxCaptureAliases {
		return fmt.Errorf("capture alias contract: worker answer batch=%d, Hub MaxCaptureAliases=%d", batch, workeripc.MaxCaptureAliases)
	}
	return nil
}
