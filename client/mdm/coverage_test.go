package mdm

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// declaredKeyConstants parses policy.go and returns every string value
// assigned to a Key* constant, so the coverage tests below cannot drift from
// the constants themselves.
func declaredKeyConstants(t *testing.T) map[string]string {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "policy.go", nil, 0)
	if err != nil {
		t.Fatalf("parse policy.go: %v", err)
	}
	keys := map[string]string{}
	ast.Inspect(f, func(n ast.Node) bool {
		gen, ok := n.(*ast.GenDecl)
		if !ok || gen.Tok != token.CONST {
			return true
		}
		for _, spec := range gen.Specs {
			vs, ok := spec.(*ast.ValueSpec)
			if !ok {
				continue
			}
			for i, name := range vs.Names {
				if !strings.HasPrefix(name.Name, "Key") || i >= len(vs.Values) {
					continue
				}
				lit, ok := vs.Values[i].(*ast.BasicLit)
				if !ok {
					continue
				}
				keys[name.Name] = strings.Trim(lit.Value, `"`)
			}
		}
		return true
	})
	if len(keys) == 0 {
		t.Fatalf("no Key constants found in policy.go")
	}
	return keys
}

// TestAllKeysCoversEveryDeclaredKey fails when a Key* constant is added to
// policy.go without registering it in allKeys, which is what canonicalises
// managed-config names on Windows and macOS. This is the regression guard for
// the missing-registration failure the platform CI catches at build time.
func TestAllKeysCoversEveryDeclaredKey(t *testing.T) {
	registered := map[string]bool{}
	for _, k := range allKeys {
		registered[k] = true
	}
	for constName, value := range declaredKeyConstants(t) {
		if !registered[value] {
			t.Errorf("%s (%q) is missing from allKeys", constName, value)
		}
	}
}

// TestTemplatesCoverEveryDeclaredKey fails when a managed key is missing from
// the administrator-facing templates. allowGroups is Windows-only and
// legitimately absent from the macOS script.
func TestTemplatesCoverEveryDeclaredKey(t *testing.T) {
	docsDir := filepath.Join("..", "..", "docs")
	templates := map[string]struct {
		file      string
		utf16     bool
		exemptKey []string
	}{
		"admx":         {file: "netbird.admx"},
		"plist":        {file: "io.netbird.client.plist"},
		"mobileconfig": {file: "netbird-macos.mobileconfig"},
		"macos.sh":     {file: "netbird-macos.sh", exemptKey: []string{KeyAllowGroups}},
		"reg":          {file: "netbird-policy.reg", utf16: true},
	}
	keys := declaredKeyConstants(t)
	for name, tmpl := range templates {
		data, err := os.ReadFile(filepath.Join(docsDir, tmpl.file))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		var content string
		if tmpl.utf16 {
			content = utf16LEToString(data)
		} else {
			content = string(data)
		}
		content = strings.ToLower(content)
		exempt := map[string]bool{}
		for _, e := range tmpl.exemptKey {
			exempt[e] = true
		}
		for constName, value := range keys {
			if exempt[value] {
				continue
			}
			if !strings.Contains(content, strings.ToLower(value)) {
				t.Errorf("%s: %s (%q) missing from template %s", name, constName, value, tmpl.file)
			}
		}
	}
}

// utf16LEToString decodes the registry export format, UTF-16LE with a BOM.
func utf16LEToString(data []byte) string {
	var b strings.Builder
	for i := 2; i+1 < len(data); i += 2 {
		c := uint16(data[i]) | uint16(data[i+1])<<8
		b.WriteRune(rune(c))
	}
	return b.String()
}

// TestPQPSKModeValueCheck pins the managed-value validation: the enum modes
// apply, anything else is dropped so a typo cannot silently disable or force
// the exchange.
func TestPQPSKModeValueCheck(t *testing.T) {
	for _, good := range []string{"auto", "off", "require"} {
		p := &Policy{values: map[string]any{KeyPQPSKMode: good}}
		if !pqPSKModeUsable(p, KeyPQPSKMode) {
			t.Errorf("mode %q must be usable", good)
		}
	}
	for _, bad := range []string{"", "on", "AUTO", "yes"} {
		p := &Policy{values: map[string]any{KeyPQPSKMode: bad}}
		if pqPSKModeUsable(p, KeyPQPSKMode) {
			t.Errorf("mode %q must be dropped", bad)
		}
	}
}
