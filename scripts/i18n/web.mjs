#!/usr/bin/env node
// Moves the web client's hard-coded Chinese text behind tr()/trx().
//
//   node scripts/i18n/web.mjs extract          writes scripts/i18n/web.zh.json (every Chinese text, as a key)
//   node scripts/i18n/web.mjs rewrite          puts the English from scripts/i18n/web.en.json in the code
//                                             and writes web/src/locales/zh.ts (English → Chinese)
//
// A text is a string literal, a template literal (its ${…} become {0}, {1}…)
// or a run of JSX text with the simple expressions between (trx, so the
// expressions may be React nodes); a line marked i18n-ignore is left alone. Upstream merges bring new Chinese text:
// extract, add the English for the new keys, rewrite.

import fs from "node:fs";
import path from "node:path";
import { createRequire } from "node:module";

const root = path.resolve(path.dirname(new URL(import.meta.url).pathname), "../..");
const require = createRequire(path.join(root, "node_modules/.pnpm/typescript@5.4.5/node_modules/typescript/package.json"));
const ts = require("typescript");

const src = path.join(root, "web/src");
const here = path.join(root, "scripts/i18n");
const CJK = /[　-〿一-鿿＀-￯]/;
const mode = process.argv[2];
if (mode !== "extract" && mode !== "rewrite") {
  console.error("usage: web.mjs extract|rewrite");
  process.exit(2);
}

const skipFile = (f) =>
  /\.test\.tsx?$/.test(f) || f.includes("__fixtures__") || f.startsWith(path.join(src, "locales")) || f === path.join(src, "lib/i18n.ts");

function files(dir, out = []) {
  for (const e of fs.readdirSync(dir, { withFileTypes: true })) {
    const p = path.join(dir, e.name);
    if (e.isDirectory()) files(p, out);
    else if (/\.tsx?$/.test(e.name) && !skipFile(p)) out.push(p);
  }
  return out;
}

const entities = { nbsp: " ", amp: "&", lt: "<", gt: ">", quot: '"', apos: "'", "#39": "'" };
const problems = [];
const keys = new Map(); // zh key → first place

const en = mode === "rewrite" ? JSON.parse(fs.readFileSync(path.join(here, "web.en.json"), "utf8")) : {};
const zhOf = new Map(); // English → Chinese
const missing = new Set();

function english(key, where) {
  if (!keys.has(key)) keys.set(key, where);
  if (mode !== "rewrite") return key;
  const e = en[key];
  if (e === undefined || e === "") {
    missing.add(key);
    return key;
  }
  const want = (key.match(/\{\d+\}/g) ?? []).sort().join();
  const got = (e.match(/\{\d+\}/g) ?? []).sort().join();
  if (want !== got) problems.push(`${where}: placeholders differ: ${JSON.stringify(key)} → ${JSON.stringify(e)}`);
  if (!zhOf.has(e)) zhOf.set(e, key);
  return e;
}

// React's whitespace rule for JSX text.
function jsxText(raw) {
  const lines = raw.split(/\r\n|\n|\r/);
  let out = "";
  lines.forEach((line, i) => {
    let l = line;
    if (i > 0) l = l.replace(/^[ \t]+/, "");
    if (i < lines.length - 1) l = l.replace(/[ \t]+$/, "");
    if (l) out += (out ? " " : "") + l;
  });
  return out.replace(/&(#?\w+);/g, (m, name) => {
    if (entities[name] !== undefined) return entities[name];
    if (/^#\d+$/.test(name)) return String.fromCodePoint(Number(name.slice(1)));
    if (/^#x[0-9a-f]+$/i.test(name)) return String.fromCodePoint(parseInt(name.slice(2), 16));
    return m;
  });
}

const hasJsx = (node) => {
  let found = false;
  const walk = (n) => {
    if (found) return;
    if (ts.isJsxElement(n) || ts.isJsxSelfClosingElement(n) || ts.isJsxFragment(n)) found = true;
    else ts.forEachChild(n, walk);
  };
  walk(node);
  return found;
};

let changed = 0;
for (const file of files(src)) {
  const text = fs.readFileSync(file, "utf8");
  if (!CJK.test(text)) continue;
  const sf = ts.createSourceFile(file, text, ts.ScriptTarget.Latest, true, file.endsWith(".tsx") ? ts.ScriptKind.TSX : ts.ScriptKind.TS);
  const rel = path.relative(root, file);
  const where = (node) => `${rel}:${sf.getLineAndCharacterOfPosition(node.getStart(sf)).line + 1}`;
  let usesTr = false;
  let usesTrx = false;
  const call = (fn, key, args, node) => {
    if (fn === "tr") usesTr = true;
    else usesTrx = true;
    return `${fn}(${JSON.stringify(english(key, where(node)))}${args.map((a) => ", " + a).join("")})`;
  };
  const placeholderClash = (s, node) => {
    if (/\{\d+\}/.test(s)) problems.push(`${where(node)}: text already looks like a placeholder: ${JSON.stringify(s)}`);
  };

  // The node's source with the Chinese inside it replaced.
  function rewrite(node) {
    const edits = [];
    ts.forEachChild(node, (c) => visit(c, edits));
    return apply(text, node.getStart(sf), node.end, edits);
  }

  function apply(s, start, end, edits) {
    edits.sort((a, b) => a.start - b.start);
    let out = "";
    let at = start;
    for (const e of edits) {
      out += s.slice(at, e.start) + e.text;
      at = e.end;
    }
    return out + s.slice(at, end);
  }

  function literal(node, edits) {
    const p = node.parent;
    if (ts.isImportDeclaration(p) || ts.isExportDeclaration(p) || ts.isLiteralTypeNode(p) || ts.isExternalModuleReference(p)) return;
    if ((ts.isPropertyAssignment(p) || ts.isPropertySignature(p) || ts.isEnumMember(p) || ts.isMethodDeclaration(p)) && p.name === node) {
      problems.push(`${where(node)}: Chinese property name left alone: ${node.getText(sf)}`);
      return;
    }
    if (ts.isCaseClause(p) || (ts.isBinaryExpression(p) && /^(===|!==|==|!=)$/.test(p.operatorToken.getText(sf)))) {
      problems.push(`${where(node)}: Chinese compared as a value, check it: ${p.getText(sf).slice(0, 120)}`);
    }
    if (ts.isCallExpression(p) && ts.isIdentifier(p.expression) && (p.expression.text === "tr" || p.expression.text === "trx")) return;
    placeholderClash(node.text, node);
    const replacement = call("tr", node.text, [], node);
    edits.push({ start: node.getStart(sf), end: node.end, text: ts.isJsxAttribute(p) ? `{${replacement}}` : replacement });
  }

  function template(node, edits) {
    if (ts.isTaggedTemplateExpression(node.parent)) {
      problems.push(`${where(node)}: Chinese in a tagged template left alone`);
      return;
    }
    let key = node.head.text;
    const args = [];
    node.templateSpans.forEach((span, i) => {
      key += `{${i}}` + span.literal.text;
      args.push(rewrite(span.expression));
    });
    placeholderClash(node.head.text + node.templateSpans.map((s) => s.literal.text).join(""), node);
    edits.push({ start: node.getStart(sf), end: node.end, text: call("tr", key, args, node) });
  }

  function children(list, edits) {
    let run = [];
    const flush = () => {
      const r = run;
      run = [];
      if (!r.some((c) => ts.isJsxText(c) && CJK.test(c.text))) {
        for (const c of r) visit(c, edits);
        return;
      }
      let key = "";
      const args = [];
      for (const c of r) {
        if (ts.isJsxText(c)) key += jsxText(c.getFullText(sf));
        else if (!c.expression) continue;
        else if ((ts.isStringLiteral(c.expression) || ts.isNoSubstitutionTemplateLiteral(c.expression)) && !CJK.test(c.expression.text)) key += c.expression.text;
        else {
          key += `{${args.length}}`;
          args.push(rewrite(c.expression));
        }
      }
      const lead = key.match(/^\s*/)[0];
      const trail = key.slice(lead.length).match(/\s*$/)[0];
      key = key.trim();
      placeholderClash(r.filter(ts.isJsxText).map((c) => c.text).join(""), r[0]);
      const space = (s) => (s ? `{${JSON.stringify(s.replace(/\s+/g, " "))}}` : "");
      const first = r[0];
      edits.push({
        start: first.getFullStart(),
        end: r[r.length - 1].end,
        text: space(lead) + `{${call(args.length ? "trx" : "tr", key, args, first)}}` + space(trail),
      });
    };
    for (const c of list) {
      if (ts.isJsxText(c) || (ts.isJsxExpression(c) && (!c.expression || !hasJsx(c.expression)))) run.push(c);
      else {
        flush();
        visit(c, edits);
      }
    }
    flush();
  }

  // Text on a line marked "i18n-ignore" is already in the language it should be.
  const ignored = (node) => {
    const { line } = sf.getLineAndCharacterOfPosition(node.getStart(sf));
    return (text.split("\n")[line] ?? "").includes("i18n-ignore");
  };

  function visit(node, edits) {
    if ((ts.isStringLiteral(node) || ts.isNoSubstitutionTemplateLiteral(node) || ts.isTemplateExpression(node)) && ignored(node)) return;
    if (ts.isStringLiteral(node) || ts.isNoSubstitutionTemplateLiteral(node)) {
      if (CJK.test(node.text)) literal(node, edits);
      return;
    }
    if (ts.isTemplateExpression(node)) {
      if ([node.head, ...node.templateSpans.map((s) => s.literal)].some((p) => CJK.test(p.text))) {
        template(node, edits);
        return;
      }
    }
    if (ts.isRegularExpressionLiteral(node) && CJK.test(node.text)) problems.push(`${where(node)}: Chinese in a regular expression: ${node.text}`);
    if (ts.isJsxElement(node) || ts.isJsxFragment(node)) {
      if (ts.isJsxElement(node)) visit(node.openingElement, edits);
      children(node.children, edits);
      return;
    }
    ts.forEachChild(node, (c) => visit(c, edits));
  }

  const edits = [];
  ts.forEachChild(sf, (c) => visit(c, edits));
  if (mode !== "rewrite" || edits.length === 0) continue;
  let out = apply(text, 0, text.length, edits);
  const names = [usesTr && "tr", usesTrx && "trx"].filter(Boolean);
  const existing = out.match(/^import \{([^}]*)\} from "~\/lib\/i18n";\n/m);
  if (existing) {
    const have = existing[1].split(",").map((s) => s.trim()).filter(Boolean);
    const all = [...new Set([...have, ...names])].sort();
    out = out.replace(existing[0], `import { ${all.join(", ")} } from "~/lib/i18n";\n`);
  } else {
    // After the last import, or at the top.
    const imports = [...sf.statements].filter(ts.isImportDeclaration);
    const line = `import { ${names.join(", ")} } from "~/lib/i18n";\n`;
    if (imports.length) {
      const end = imports[imports.length - 1].end;
      const shift = edits.filter((e) => e.end <= end).reduce((n, e) => n + e.text.length - (e.end - e.start), 0);
      const insertAt = out.indexOf("\n", end + shift) + 1;
      out = out.slice(0, insertAt) + line + out.slice(insertAt);
    } else {
      const directive = out.match(/^(\/\/[^\n]*\n|\s*\n)*/)[0];
      out = directive + line + (directive ? "\n" : "") + out.slice(directive.length);
    }
  }
  fs.writeFileSync(file, out);
  changed++;
}

if (mode === "extract") {
  const prior = fs.existsSync(path.join(here, "web.en.json")) ? JSON.parse(fs.readFileSync(path.join(here, "web.en.json"), "utf8")) : {};
  const list = Object.fromEntries([...keys.keys()].map((k) => [k, prior[k] ?? ""]));
  fs.writeFileSync(path.join(here, "web.zh.json"), JSON.stringify([...keys.keys()], null, 1) + "\n");
  console.log(`${keys.size} texts, ${Object.values(list).filter((v) => !v).length} without English`);
} else {
  // Keep what the catalog had, add the new text, drop what no tr()/trx() uses any more.
  const catalog = path.join(src, "locales/zh.ts");
  const merged = new Map();
  if (fs.existsSync(catalog)) {
    for (const m of fs.readFileSync(catalog, "utf8").matchAll(/^  ("(?:[^"\\]|\\.)*"): ("(?:[^"\\]|\\.)*"),$/gm)) merged.set(JSON.parse(m[1]), JSON.parse(m[2]));
  }
  for (const [e, z] of zhOf) if (!merged.has(e)) merged.set(e, z);
  const used = new Set();
  for (const file of files(src)) {
    const t = fs.readFileSync(file, "utf8");
    for (const m of t.matchAll(/\btrx?\(\s*("(?:[^"\\]|\\.)*")/g)) used.add(JSON.parse(m[1]));
  }
  const zh = [...merged.entries()].filter(([e]) => used.has(e)).sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0));
  const body = zh.map(([e, z]) => `  ${JSON.stringify(e)}: ${JSON.stringify(z)},`).join("\n");
  fs.mkdirSync(path.join(src, "locales"), { recursive: true });
  fs.writeFileSync(
    path.join(src, "locales/zh.ts"),
    `// Chinese for the client's English text. Generated by scripts/i18n/web.mjs.\n\nconst zh: Record<string, string> = {\n${body}\n};\n\nexport default zh;\n`,
  );
  console.log(`${changed} files rewritten, ${zh.length} catalog entries, ${missing.size} without English`);
  for (const m of missing) console.log("  missing:", JSON.stringify(m));
}
for (const p of problems) console.log(p);
