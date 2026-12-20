package flow

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestHelperPreludeDefinesEveryHelper guards the real bug found in production:
// two different preludes existed, the idempotency guard kept whichever ran
// first, and a later step called byText on an object that never had it.
//
// This runs the actual prelude in Node against a stub DOM, so it fails if any
// helper the flow uses is missing.
func TestHelperPreludeDefinesEveryHelper(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not available; skipping JS execution test")
	}

	script := `
// Minimal DOM/browser stubs: enough for the helpers to install and be called.
global.window = {};
global.document = {
  querySelectorAll: () => [],
};
global.getComputedStyle = () => ({ visibility: 'visible', display: 'block' });
` + helperPrelude + `
const need = ['visible', 'byText', 'setValue'];
const missing = need.filter(k => typeof window.__apHelpers[k] !== 'function');
if (missing.length) {
  console.error('MISSING:' + missing.join(','));
  process.exit(1);
}
// Calling byText must not throw on an empty document.
const out = window.__apHelpers.byText('button', 'x');
if (!Array.isArray(out)) { console.error('byText did not return an array'); process.exit(1); }
console.log('OK');
`
	tmp, err := os.CreateTemp(t.TempDir(), "prelude-*.js")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tmp.WriteString(script); err != nil {
		t.Fatal(err)
	}
	tmp.Close()

	cmd := exec.Command(node, tmp.Name())
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("prelude failed in node: %v\n%s", err, stderr.String())
	}
	if !strings.Contains(string(out), "OK") {
		t.Fatalf("unexpected node output: %s", out)
	}
}

// TestClickExpressionUsesInstalledHelpers ensures clickText's expression only
// calls helpers that the same prelude installs.
func TestClickExpressionUsesInstalledHelpers(t *testing.T) {
	if !strings.Contains(helperPrelude, "byText") {
		t.Fatal("helper prelude must define byText (clickText depends on it)")
	}
	expr := jsClickByText
	for _, helper := range []string{"__apHelpers.byText", "__apHelpers.visible"} {
		if strings.Contains(expr, helper) && !strings.Contains(helperPrelude, strings.TrimPrefix(helper, "__apHelpers.")) {
			t.Errorf("expression calls %s but the prelude does not define it", helper)
		}
	}
}

// TestNoDuplicateHelperDefinitions catches a second prelude being reintroduced.
func TestNoDuplicateHelperDefinitions(t *testing.T) {
	src, err := os.ReadFile("dom.go")
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(src), "__apHelpers = {"); n != 1 {
		t.Fatalf("expected exactly one helper definition, found %d", n)
	}
}
