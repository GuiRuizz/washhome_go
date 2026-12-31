package i18n

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestMatch(t *testing.T) {
	for header, want := range map[string]string{
		"": Portuguese, "pt-BR,pt;q=0.9,en;q=0.8": Portuguese, "pt-PT": Portuguese, "fr": Portuguese, "???": Portuguese,
		"en": English, "en-US,en;q=0.9,pt;q=0.8": English, "fr,en;q=0.5": English,
	} {
		if got := Match(header); got != want {
			t.Errorf("Match(%q) = %s, want %s", header, got, want)
		}
	}
}

func TestTranslate(t *testing.T) {
	for text, want := range map[string]string{
		"Lavagem Completa": "Full Wash",
		"o campo Name deve ter no mínimo 3 caracteres": "the field Name must have at least 3 characters",
		"Lavagem Premium não é feita em moto":          "Premium Wash is not available for motorcycles",
		"Bônus: Lavagens da semana · nível 2":          "Bonus: Washes this week · level 2",
		"Taxa de 5% (a partir do 3º saque da semana)":  "5% fee (from withdrawal number 3 of the week)",
		"o saque mínimo é de R$ 10,00":                 "the smallest withdrawal is R$ 10.00",
		"um texto de alguém":                           "um texto de alguém",
	} {
		if got := T(English, text); got != want {
			t.Errorf("T(%q) = %q, want %q", text, got, want)
		}
		if got := T(Portuguese, text); got != text {
			t.Errorf("Portuguese changed: %q", got)
		}
	}
}

func TestDataTranslatesOnlyTextFields(t *testing.T) {
	in := map[string]any{"id": "Loja", "cents": int64(9007199254740993), "items": []map[string]any{{"name": "Loja", "brandName": "Loja"}}}
	raw, _ := json.Marshal(Data(English, in))
	if want := `{"cents":9007199254740993,"id":"Loja","items":[{"brandName":"Loja","name":"Store"}]}`; string(raw) != want {
		t.Errorf("got %s", raw)
	}
}

func TestTranslationsKeepTheValues(t *testing.T) {
	for source, translation := range english {
		if !slices.Equal(verb.FindAllString(source, -1), verb.FindAllString(translation, -1)) {
			t.Errorf("values differ: %q / %q", source, translation)
		}
	}
}

// TestEveryTextHasEnglish reads the code: a message for people without an entry
// in the dictionary fails here.
func TestEveryTextHasEnglish(t *testing.T) {
	ignored := []string{
		// Never sent: the handler answers "corpo da requisição inválido", or a log.
		"data/hora inválida: %s",
		"fotos do serviço não podem ser alteradas nem apagadas",
		"registros da carteira não podem ser alterados nem apagados",
		// In the dictionary with the prefix of the order id.
		"Serviço %s",
	}
	letters := regexp.MustCompile(`[À-ÿ]`)
	known := map[string]bool{}
	for source := range english {
		known[verb.ReplaceAllString(source, "%s")] = true
	}
	check := func(pos token.Position, text string) {
		text = verb.ReplaceAllString(text, "%s")
		if !known[text] && !slices.Contains(ignored, text) {
			t.Errorf("%s: no English for %q", pos, text)
		}
	}
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// Startup errors, file storage and seeds: administrators read those, or the
		// catalog entries are in the dictionary already.
		if d.IsDir() && slices.Contains([]string{"config", "storage", "database", "i18n"}, d.Name()) {
			return filepath.SkipDir
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		files := token.NewFileSet()
		file, err := parser.ParseFile(files, path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.CallExpr:
				if f, ok := n.Fun.(*ast.SelectorExpr); ok && len(n.Args) > 0 {
					if pkg, ok := f.X.(*ast.Ident); ok && pkg.Name == "httpx" && f.Sel.Name != "Internal" {
						if text, literal := join(n.Args[len(n.Args)-1]); literal {
							check(files.Position(n.Pos()), text)
							return false
						}
					}
				}
			case ast.Expr:
				if text, literal := join(n); literal && letters.MatchString(text) {
					check(files.Position(n.Pos()), text)
					return false
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// join returns a string expression with %s in place of what is not a literal.
func join(e ast.Expr) (text string, literal bool) {
	switch e := e.(type) {
	case *ast.BasicLit:
		if e.Kind == token.STRING {
			text, _ = strconv.Unquote(e.Value)
			return text, true
		}
	case *ast.BinaryExpr:
		if e.Op == token.ADD {
			left, a := join(e.X)
			right, b := join(e.Y)
			return left + right, a || b
		}
	}
	return "%s", false
}
