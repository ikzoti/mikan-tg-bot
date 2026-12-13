import test from "node:test";
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import vm from "node:vm";

function loadCore() {
  const code = readFileSync(new URL("../internal/addon/ui/core.js", import.meta.url), "utf8");
  const ctx = {
    window: {
      addEventListener: () => {},
      parent: { postMessage: () => {} },
    },
    document: {
      addEventListener: () => {},
      getElementById: () => null,
    },
    URL,
    Map,
    Set,
    setTimeout,
    clearTimeout,
  };
  vm.runInNewContext(code, ctx);
  return ctx.window.K;
}

test("renderMarkdown escapes XSS payloads and blocks javascript: links", () => {
  const K = loadCore();

  const xss1 = K.renderMarkdown('<script>alert(1)</script> **bold** __under__ *ital* ~~strike~~ ||secret||');
  assert.ok(!xss1.includes("<script>"));
  assert.ok(xss1.includes("&lt;script&gt;"));
  assert.ok(xss1.includes("<b>bold</b>"));
  assert.ok(xss1.includes("<u>under</u>"));
  assert.ok(xss1.includes("<i>ital</i>"));
  assert.ok(xss1.includes("<s>strike</s>"));
  assert.ok(xss1.includes('class="tg-spoiler"'));

  const jsLink = K.renderMarkdown('[click](javascript:alert(1))');
  assert.ok(!jsLink.includes("<a "), "javascript: links must not render as anchors");

  const attrBreak = K.renderMarkdown('[ok](https://example.com/"onmouseover="alert(1))');
  assert.ok(!attrBreak.includes('"onmouseover='), "quotes in URL must stay escaped");

  const safeLink = K.renderMarkdown('[docs](https://example.com/help)');
  assert.ok(safeLink.includes('<a href="https://example.com/help"'));

  const quote = K.renderMarkdown('> line 1\n> **line 2**');
  assert.ok(quote.includes("<blockquote>line 1\n<b>line 2</b></blockquote>"));

  // Multiple links + underscore variables must never break target="_blank" or href attributes.
  const twoLinks = K.renderMarkdown('[One](https://a.example) and [Two](https://b.example) {first_name}', { first_name: "Аня" });
  assert.equal((twoLinks.match(/target="_blank" rel="noopener noreferrer"/g) || []).length, 2);
  assert.ok(!twoLinks.includes("<i>blank"), "underscore regex must not corrupt target=_blank");
  assert.ok(twoLinks.includes("Аня"));

  // {var} inside href must not inject <span class="var-hl"> markup inside href attribute.
  const varHref = K.renderMarkdown('[Open](https://example.com/{tg_id})');
  assert.ok(varHref.includes('<a href="https://example.com/{tg_id}" target="_blank" rel="noopener noreferrer">Open</a>'), varHref);

  // Backslash-escaped formatting stays literal and prototype keys are ignored.
  const esc = K.renderMarkdown('\\*literal\\* {constructor}', {});
  assert.ok(!esc.includes("<i>literal</i>"));
  assert.ok(esc.includes("*literal*"));
  assert.ok(esc.includes('<span class="var-hl">{constructor}</span>'));

  // Inline Telegram Premium custom emoji syntax renders safely and rejects non-numeric IDs.
  const prem = K.renderMarkdown('[📱](tg://emoji?id=5399978620808638859)');
  assert.ok(prem.includes('class="tg-custom-emoji"') && prem.includes('5399978620808638859'));
  const badPrem = K.renderMarkdown('[📱](tg://emoji?id="onload=alert(1))');
  assert.ok(!badPrem.includes('class="tg-custom-emoji"'));
  assert.ok(!badPrem.includes('"onload='));
});

test("every $(" + '"id"' + ") referenced in UI scripts exists in index.html", () => {
  const html = readFileSync(new URL("../internal/addon/ui/index.html", import.meta.url), "utf8");
  const htmlIds = new Set([...html.matchAll(/\bid="([^"]+)"/g)].map((m) => m[1]));
  const scripts = ["core.js", "menu.js", "notify.js", "broadcast.js", "look.js", "settings.js"];
  const missing = [];
  for (const name of scripts) {
    const src = readFileSync(new URL("../internal/addon/ui/" + name, import.meta.url), "utf8");
    for (const m of src.matchAll(/\$\("([^"]+)"\)/g)) {
      if (!htmlIds.has(m[1])) {
        missing.push(`${name}: #${m[1]}`);
      }
    }
  }
  assert.deepEqual(missing, [], "Missing DOM IDs in index.html: " + missing.join(", "));
});

test("UI scripts contain no unsafe innerHTML assignments outside renderMarkdown", () => {
  const scripts = ["core.js", "menu.js", "notify.js", "broadcast.js", "look.js", "settings.js"];
  for (const name of scripts) {
    const src = readFileSync(new URL("../internal/addon/ui/" + name, import.meta.url), "utf8");
    const matches = [...src.matchAll(/\.innerHTML\s*=/g)];
    if (name === "core.js") {
      assert.equal(matches.length, 1, "core.js should only assign innerHTML once for sanitized renderMarkdown");
    } else {
      assert.equal(matches.length, 0, `${name} must not use innerHTML`);
    }
  }
});

test("UI contains no HTML <form> or submit buttons (Mikan iframe sandbox omits allow-forms)", () => {
  const html = readFileSync(new URL("../internal/addon/ui/index.html", import.meta.url), "utf8");
  assert.ok(!/<form\b/i.test(html), "index.html must not contain <form> tags");
  assert.ok(!/type\s*=\s*["']submit["']/i.test(html), "index.html must not contain submit buttons");
  const scripts = ["core.js", "menu.js", "notify.js", "broadcast.js", "look.js", "settings.js"];
  for (const name of scripts) {
    const src = readFileSync(new URL("../internal/addon/ui/" + name, import.meta.url), "utf8");
    assert.ok(!/\.onsubmit\b/.test(src), `${name} must not rely on onsubmit inside sandboxed iframe`);
  }
});

test("style.css enforces [hidden] { display: none !important } so flex/grid never leak hidden elements", () => {
  const css = readFileSync(new URL("../internal/addon/ui/style.css", import.meta.url), "utf8");
  assert.match(css, /\[hidden\]\s*\{\s*display\s*:\s*none\s*!important\s*;?\s*\}/);
});
