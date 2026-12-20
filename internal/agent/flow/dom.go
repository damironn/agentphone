package flow

import (
	"context"
	"fmt"
	"time"
)

// The JS helpers below run inside the page. They use Chrome's native value
// setter so React-controlled inputs receive a real "input" event, which plain
// el.value assignment does not trigger.

const jsClickByText = `%s
const cands = window.__apHelpers.byText('button, a, [role="button"], div[role="button"]', %q);
if (!cands.length) return 'missing';
const match = cands[0];
match.scrollIntoView({block:'center'});
match.click();
return 'clicked';`

// clickText clicks the first visible element whose text matches re.
func (r *Runner) clickText(ctx context.Context, re string) error {
	expr := fmt.Sprintf(jsClickByText, helperPrelude, re)
	res, err := r.b.EvalString(ctx, expr)
	if err != nil {
		return fmt.Errorf("click %q: %w", re, err)
	}
	if res != "clicked" {
		return fmt.Errorf("click %q: element not found", re)
	}
	return nil
}

// typeInto sets the value of the first visible input matching sel.
func (r *Runner) typeInto(ctx context.Context, sel, value string) error {
	expr := fmt.Sprintf(`
%s
const el = [...document.querySelectorAll(%q)].find(e => window.__apHelpers.visible(e) && !e.disabled);
if (!el) return 'missing';
el.focus();
window.__apHelpers.setValue(el, %q);
return 'ok';`, helperPrelude, sel, value)
	res, err := r.b.EvalString(ctx, expr)
	if err != nil {
		return fmt.Errorf("type into %s: %w", sel, err)
	}
	if res != "ok" {
		return fmt.Errorf("type into %s: input not found", sel)
	}
	return nil
}

// selectByLabel drives the AgentPhone custom dropdown: it clicks the trigger
// under a field label, clicks the option with matching visible text, then
// verifies the trigger now shows that text. Verification matters because the
// dropdown renders its items as plain <button>s in a floating div — a click that
// misses leaves the field silently empty, and the form then refuses to submit.
func (r *Runner) selectByLabel(ctx context.Context, fieldLabel, optionText string) error {
	openExpr := fmt.Sprintf(`
%s
const labels = [...document.querySelectorAll('label')]
  .filter(l => (l.innerText||'').trim().split('\n')[0].trim() === %q);
if (!labels.length) return 'missing_label';
const wrap = labels[0].parentElement;
const trigger = wrap.querySelector('button[type="button"]') || wrap.querySelector('button, [role="combobox"], select');
if (!trigger) return 'missing_trigger';
trigger.scrollIntoView({block:'center'});
trigger.click();
return 'opened';`, helperPrelude, fieldLabel)

	if res, err := r.b.EvalString(ctx, openExpr); err != nil {
		return fmt.Errorf("open dropdown %q: %w", fieldLabel, err)
	} else if res != "opened" {
		return fmt.Errorf("open dropdown %q: %s", fieldLabel, res)
	}

	if err := r.sleep(ctx, r.opts.PollInterval); err != nil {
		return err
	}

	// The open menu is the floating div that is a sibling of the trigger.
	// Options are its direct <button> children (the component uses no roles).
	pickExpr := fmt.Sprintf(`
%s
const labels = [...document.querySelectorAll('label')]
  .filter(l => (l.innerText||'').trim().split('\n')[0].trim() === %q);
if (!labels.length) return 'missing_label';
const wrap = labels[0].parentElement;
const menus = [...wrap.querySelectorAll('div')].filter(d => {
  const s = getComputedStyle(d);
  return s.position === 'absolute' && window.__apHelpers.visible(d);
});
if (!menus.length) return 'no_menu';
const menu = menus[0];
const want = %q.trim().toLowerCase();
const items = [...menu.querySelectorAll('button')]
  .filter(b => (b.innerText||'').trim().toLowerCase() === want);
if (!items.length) {
  return 'no_option:' + [...menu.querySelectorAll('button')].map(b => (b.innerText||'').trim()).join(' | ');
}
items[0].click();
return 'picked';`, helperPrelude, fieldLabel, optionText)

	res, err := r.b.EvalString(ctx, pickExpr)
	if err != nil {
		return fmt.Errorf("pick option %q for %q: %w", optionText, fieldLabel, err)
	}
	if res != "picked" {
		return fmt.Errorf("pick option %q for %q: %s", optionText, fieldLabel, res)
	}

	// Verify: the trigger must now display the chosen label instead of "Select...".
	if err := r.sleep(ctx, 150*time.Millisecond); err != nil {
		return err
	}
	verifyExpr := fmt.Sprintf(`
%s
const labels = [...document.querySelectorAll('label')]
  .filter(l => (l.innerText||'').trim().split('\n')[0].trim() === %q);
if (!labels.length) return 'missing_label';
const wrap = labels[0].parentElement;
const trigger = wrap.querySelector('button[type="button"]') || wrap.querySelector('button');
if (!trigger) return 'missing_trigger';
const shown = (trigger.innerText||'').trim();
return shown.toLowerCase().includes(%q.toLowerCase()) ? 'ok' : ('stuck:' + shown);`,
		helperPrelude, fieldLabel, optionText)

	got, err := r.b.EvalString(ctx, verifyExpr)
	if err != nil {
		return fmt.Errorf("verify %q: %w", fieldLabel, err)
	}
	if got != "ok" {
		return fmt.Errorf("dropdown %q did not take %q (%s)", fieldLabel, optionText, got)
	}
	return nil
}

// helperPrelude installs the shared page helpers. It is idempotent and carries
// every function the flow uses, so a page installs it once and later steps do
// not redefine it (earlier versions shipped two different preludes, and the
// guard meant whichever ran first won — leaving byText undefined).
const helperPrelude = `
if (!window.__apHelpers || !window.__apHelpers.byText) {
  window.__apHelpers = {
    visible(el) {
      if (!el) return false;
      const r = el.getBoundingClientRect();
      const s = getComputedStyle(el);
      return r.width > 0 && r.height > 0 && s.visibility !== 'hidden' && s.display !== 'none';
    },
    byText(sel, re) {
      const rx = new RegExp(re, 'i');
      return [...document.querySelectorAll(sel)]
        .filter(e => this.visible(e) &&
          rx.test(((e.innerText || e.value || e.getAttribute('aria-label') || '').trim())));
    },
    setValue(el, v) {
      const proto = el.tagName === 'TEXTAREA' ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
      const setter = Object.getOwnPropertyDescriptor(proto, 'value').set;
      setter.call(el, v);
      el.dispatchEvent(new Event('input', { bubbles: true }));
      el.dispatchEvent(new Event('change', { bubbles: true }));
    }
  };
}
`

// exprWithHelpers prefixes an expression with the shared page helpers.
func exprWithHelpers(expr string) string { return helperPrelude + expr }

// ensureHelpers installs the shared helpers on the current page.
func (r *Runner) ensureHelpers(ctx context.Context) error {
	_, err := r.b.EvalString(ctx, helperPrelude+"return 'ok';")
	return err
}

// helperPrefix is the raw prelude text for expressions that inline JS.
const helperPrefix = helperPrelude
