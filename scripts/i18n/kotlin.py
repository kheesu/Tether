#!/usr/bin/env python3
"""Moves the Android app's hard-coded Chinese text behind tr().

  python3 scripts/i18n/kotlin.py extract   writes scripts/i18n/android.zh.json
  python3 scripts/i18n/kotlin.py rewrite   puts the English from scripts/i18n/android.en.json in the
                                           code and regenerates L10nZh.kt (English -> Chinese)

A text is a string literal; its ${...} and $name templates become {0}, {1}...
and the arguments of tr(). Lines marked i18n-ignore, const vals and
annotation arguments are left alone; `"…" ->` (a when branch) is reported.
"""

import json
import os
import re
import sys

ROOT = os.path.abspath(os.path.join(os.path.dirname(__file__), "../.."))
SRC = os.path.join(ROOT, "android/app/src/main/kotlin")
PKG_DIR = os.path.join(SRC, "io/github/kheesu/tether")
HERE = os.path.join(ROOT, "scripts/i18n")
CJK = re.compile(r"[　-〿一-鿿＀-￯]")
SKIP = {"L10n.kt", "L10nZh.kt"}


class Lit:
    """A string literal: [start, end) in the source, its parts (text or ('expr', src))."""

    def __init__(self, start, end, parts, raw):
        self.start, self.end, self.parts, self.raw = start, end, parts, raw


def parse_string(s, i):
    """s[i] starts a string literal; returns (Lit, end)."""
    raw = s.startswith('"""', i)
    j = i + (3 if raw else 1)
    parts, buf = [], []
    while True:
        if j >= len(s):
            raise ValueError("unterminated string at %d" % i)
        if raw and s.startswith('"""', j):
            # A raw string may end with extra quotes: """a"""" is a" .
            while s.startswith('""""', j):
                buf.append('"')
                j += 1
            j += 3
            break
        c = s[j]
        if not raw and c == '"':
            j += 1
            break
        if not raw and c == "\\":
            esc = s[j + 1]
            table = {"n": "\n", "t": "\t", "r": "\r", "b": "\b", '"': '"', "'": "'", "\\": "\\", "$": "$"}
            if esc == "u":
                buf.append(chr(int(s[j + 2 : j + 6], 16)))
                j += 6
            else:
                buf.append(table.get(esc, esc))
                j += 2
            continue
        if c == "$" and j + 1 < len(s) and s[j + 1] == "{":
            depth, k = 1, j + 2
            while depth:
                if s[k] == '"':
                    _, k = parse_string(s, k)
                    continue
                if s[k] == "{":
                    depth += 1
                elif s[k] == "}":
                    depth -= 1
                k += 1
            if buf:
                parts.append("".join(buf))
                buf = []
            parts.append(("expr", s[j + 2 : k - 1]))
            j = k
            continue
        if c == "$" and j + 1 < len(s) and (s[j + 1].isalpha() or s[j + 1] == "_"):
            m = re.match(r"[A-Za-z_][A-Za-z0-9_]*", s[j + 1 :])
            if buf:
                parts.append("".join(buf))
                buf = []
            parts.append(("expr", m.group(0)))
            j += 1 + len(m.group(0))
            continue
        buf.append(c)
        j += 1
    if buf:
        parts.append("".join(buf))
    return Lit(i, j, parts, raw), j


def literals(s):
    """Every top-level string literal in Kotlin source s (nested ones are inside ${})."""
    out, i, n = [], 0, len(s)
    while i < n:
        if s.startswith("//", i):
            i = s.find("\n", i)
            i = n if i < 0 else i
        elif s.startswith("/*", i):
            depth, i = 1, i + 2
            while depth and i < n:
                if s.startswith("/*", i):
                    depth, i = depth + 1, i + 2
                elif s.startswith("*/", i):
                    depth, i = depth - 1, i + 2
                else:
                    i += 1
        elif s[i] == "'":
            # A char literal: 'a', '\n', 'A'.
            m = re.match(r"'(\\u[0-9a-fA-F]{4}|\\.|[^'\\])'", s[i:])
            i += len(m.group(0)) if m else 1
        elif s[i] == '"':
            lit, i = parse_string(s, i)
            out.append(lit)
        else:
            i += 1
    return out


def text_of(lit):
    return "".join(p if isinstance(p, str) else "" for p in lit.parts)


def kquote(s):
    out = []
    for c in s:
        if c == "\\":
            out.append("\\\\")
        elif c == '"':
            out.append('\\"')
        elif c == "$":
            out.append("\\$")
        elif c == "\n":
            out.append("\\n")
        elif c == "\t":
            out.append("\\t")
        elif c == "\r":
            out.append("\\r")
        else:
            out.append(c)
    return '"' + "".join(out) + '"'


def main():
    mode = sys.argv[1] if len(sys.argv) > 1 else ""
    if mode not in ("extract", "rewrite"):
        sys.exit("usage: kotlin.py extract|rewrite")
    en = json.load(open(os.path.join(HERE, "android.en.json"))) if mode == "rewrite" else {}
    keys, zh_of, problems, missing = {}, {}, [], set()
    changed = 0

    def english(key, where):
        keys.setdefault(key, where)
        if mode != "rewrite":
            return key
        e = en.get(key)
        if not e:
            missing.add(key)
            return key
        if sorted(re.findall(r"\{\d+\}", key)) != sorted(re.findall(r"\{\d+\}", e)):
            problems.append("%s: placeholders differ: %r -> %r" % (where, key, e))
        zh_of.setdefault(e, key)
        return e

    def rewrite_expr(src, where):
        """An expression inside ${}: rewrite the Chinese literals in it too."""
        return rewrite_text(src, where)[0]

    def rewrite_text(s, where_file):
        edits = []
        line_starts = [0] + [m.end() for m in re.finditer("\n", s)]

        def line_of(pos):
            lo, hi = 0, len(line_starts)
            while lo + 1 < hi:
                mid = (lo + hi) // 2
                if line_starts[mid] <= pos:
                    lo = mid
                else:
                    hi = mid
            return lo

        for lit in literals(s):
            if not CJK.search(text_of(lit)) and not any(not isinstance(p, str) and CJK.search(p[1]) for p in lit.parts):
                continue
            ln = line_of(lit.start)
            line = s[line_starts[ln] : line_starts[ln + 1] if ln + 1 < len(line_starts) else len(s)]
            where = "%s:%d" % (where_file, ln + 1)
            if "i18n-ignore" in line:
                continue
            prev = s[line_starts[ln - 1] : line_starts[ln]] if ln > 0 else ""
            if re.search(r"\bconst\s+val\b", line) or re.search(r"\bconst\s+val\b[^=]*=\s*$", prev):
                problems.append(where + ": Chinese const val left alone")
                continue
            before = s[max(0, lit.start - 200) : lit.start]
            if re.search(r"@[A-Za-z.]+\(\s*$", before):
                problems.append(where + ": Chinese annotation argument left alone")
                continue
            if re.match(r"\s*->", s[lit.end : lit.end + 10]) and re.search(r"(^|[,\n])\s*$", before):
                problems.append(where + ": Chinese when-branch condition, check it")
            if s[max(0, lit.start - 3) : lit.start] == "tr(":
                continue
            if not CJK.search(text_of(lit)):
                # Chinese only inside ${...}: rewrite the expressions, keep the literal.
                out, at = [], lit.start
                inner = s[lit.start : lit.end]
                new = inner
                for p in lit.parts:
                    if not isinstance(p, str) and CJK.search(p[1]):
                        new = new.replace("${" + p[1] + "}", "${" + rewrite_expr(p[1], where_file) + "}", 1)
                edits.append((lit.start, lit.end, new))
                continue
            key, args = "", []
            for p in lit.parts:
                if isinstance(p, str):
                    if re.search(r"\{\d+\}", p):
                        problems.append(where + ": text already looks like a placeholder")
                    key += p
                else:
                    key += "{%d}" % len(args)
                    args.append(rewrite_expr(p[1], where_file).strip())
            e = english(key, where)
            call = "tr(" + kquote(e) + "".join(", " + a for a in args) + ")"
            edits.append((lit.start, lit.end, call))
        out, at = [], 0
        for a, b, t in sorted(edits):
            out.append(s[at:a])
            out.append(t)
            at = b
        out.append(s[at:])
        return "".join(out), bool(edits)

    for dirpath, _, files in os.walk(SRC):
        for f in sorted(files):
            if not f.endswith(".kt") or f in SKIP:
                continue
            path = os.path.join(dirpath, f)
            s = open(path, encoding="utf-8").read()
            if not CJK.search(s):
                continue
            rel = os.path.relpath(path, ROOT)
            new, did = rewrite_text(s, rel)
            if mode == "rewrite" and did and new != s:
                pkg = re.search(r"^package\s+([\w.]+)", new, re.M).group(1)
                if pkg != "io.github.kheesu.tether" and not re.search(r"^import io\.github\.kheesu\.tether\.tr$", new, re.M):
                    m = list(re.finditer(r"^import .*$", new, re.M))
                    at = m[-1].end() if m else re.search(r"^package .*$", new, re.M).end()
                    new = new[:at] + "\nimport io.github.kheesu.tether.tr" + new[at:]
                open(path, "w", encoding="utf-8").write(new)
                changed += 1

    if mode == "extract":
        json.dump(list(keys), open(os.path.join(HERE, "android.zh.json"), "w"), ensure_ascii=False, indent=1)
        print("%d texts" % len(keys))
    else:
        cat = os.path.join(PKG_DIR, "L10nZh.kt")
        merged = {}
        if os.path.exists(cat):
            for m in re.finditer(r'^    ("(?:[^"\\]|\\.)*") to ("(?:[^"\\]|\\.)*"),$', open(cat, encoding="utf-8").read(), re.M):
                merged[json.loads(m.group(1).replace("\\$", "$"))] = json.loads(m.group(2).replace("\\$", "$"))
        for e, z in zh_of.items():
            merged.setdefault(e, z)
        used = set()
        for dirpath, _, files in os.walk(SRC):
            for f in files:
                if f.endswith(".kt") and f not in SKIP:
                    for lit in literals(open(os.path.join(dirpath, f), encoding="utf-8").read()):
                        used.add(text_of(lit))
        lines = ["    %s to %s," % (kquote(e), kquote(z)) for e, z in sorted(merged.items()) if e in used]
        open(cat, "w", encoding="utf-8").write(
            "// Generated by scripts/i18n/kotlin.py; entries may be added by hand.\n\npackage io.github.kheesu.tether\n\n"
            "/** Chinese for the app's English text. */\ninternal val zhText: Map<String, String> = mapOf(\n" + "\n".join(lines) + "\n)\n"
        )
        print("%d files rewritten, %d catalog entries, %d without English" % (changed, len(lines), len(missing)))
        for m in sorted(missing):
            print("  missing:", repr(m))
    for p in problems:
        print(p)


main()
