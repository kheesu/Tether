(() => {
  if (window.__tetherAnnotate) return;

  const MAX_TEXT = 160;
  const MAX_REGION_ITEMS = 10;
  const SOURCE_ATTRS = [
    "data-tsd-source",
    "data-astro-source-file",
    "data-v-inspector",
    "data-insp-path",
    "data-inspector-relative-path",
    "data-source-loc",
  ];
  const IGNORED_COMPONENTS = new Set([
    "Fragment",
    "StrictMode",
    "Suspense",
    "Profiler",
    "Provider",
    "Consumer",
    "Context",
    "Anonymous",
  ]);
  const SKIP_TAGS = new Set([
    "HTML",
    "HEAD",
    "BODY",
    "SCRIPT",
    "STYLE",
    "LINK",
    "META",
    "NOSCRIPT",
    "TEMPLATE",
    "BR",
    "WBR",
  ]);

  function cssEscape(value) {
    if (typeof CSS !== "undefined" && typeof CSS.escape === "function") {
      return CSS.escape(value);
    }
    return String(value).replace(/([^\w-])/g, "\\$1");
  }

  function cleanText(raw, limit = MAX_TEXT) {
    if (!raw) return "";
    const text = String(raw).replace(/\s+/g, " ").trim();
    if (text.length <= limit) return text;
    return text.slice(0, limit - 1) + "…";
  }

  function elementText(el, limit = MAX_TEXT) {
    if (!el) return "";
    const tag = el.tagName ? el.tagName.toUpperCase() : "";
    if (tag === "INPUT" || tag === "TEXTAREA") {
      const val = el.value || el.getAttribute("placeholder") || el.getAttribute("aria-label") || "";
      return cleanText(val, limit);
    }
    if (tag === "IMG") {
      return cleanText(el.getAttribute("alt") || el.getAttribute("aria-label") || "", limit);
    }
    const text = cleanText(el.innerText || el.textContent || "", limit);
    if (text) return text;
    return cleanText(el.getAttribute("aria-label") || el.getAttribute("title") || "", limit);
  }

  function isUnique(root, selector) {
    try {
      return root.querySelectorAll(selector).length === 1;
    } catch {
      return false;
    }
  }

  function uniqueSelector(el) {
    if (!el || el.nodeType !== 1) return "";
    const root = el.getRootNode && el.getRootNode().querySelectorAll ? el.getRootNode() : document;

    if (el.id) {
      const byId = `#${cssEscape(el.id)}`;
      if (isUnique(root, byId)) return byId;
    }

    const testId = el.getAttribute && el.getAttribute("data-testid");
    if (testId) {
      const byTestId = `[data-testid="${cssEscape(testId)}"]`;
      if (isUnique(root, byTestId)) return byTestId;
    }

    const parts = [];
    let cur = el;
    while (cur && cur.nodeType === 1 && cur !== document.documentElement) {
      const tag = cur.tagName.toLowerCase();
      if (cur.id) {
        const byId = `#${cssEscape(cur.id)}`;
        if (isUnique(root, byId)) {
          parts.unshift(byId);
          break;
        }
      }
      const tid = cur.getAttribute && cur.getAttribute("data-testid");
      if (tid) {
        const byTid = `[data-testid="${cssEscape(tid)}"]`;
        if (isUnique(root, byTid)) {
          parts.unshift(byTid);
          break;
        }
      }
      if (tag === "body") {
        parts.unshift("body");
        break;
      }

      let seg = tag;
      const parent = cur.parentElement;
      if (parent) {
        let sameTag = 0;
        let idx = 0;
        for (let i = 0; i < parent.children.length; i++) {
          const sib = parent.children[i];
          if (sib.tagName === cur.tagName) {
            sameTag++;
            if (sib === cur) idx = sameTag;
          }
        }
        if (sameTag > 1) {
          seg += `:nth-of-type(${idx})`;
        }
      }
      parts.unshift(seg);
      const candidate = parts.join(" > ");
      if (isUnique(root, candidate)) return candidate;
      cur = parent;
    }
    return parts.join(" > ");
  }

  function compactSelector(el) {
    if (!el || el.nodeType !== 1) return "";
    if (el.id) return `#${cssEscape(el.id)}`;
    const tag = el.tagName.toLowerCase();
    const cls =
      typeof el.className === "string"
        ? el.className
            .trim()
            .split(/\s+/)
            .filter((c) => c && !/^[a-z0-9_-]{12,}$/i.test(c) && !c.includes(":"))
            .slice(0, 2)
        : [];
    if (cls.length > 0) return `${tag}.${cls.map(cssEscape).join(".")}`;
    return uniqueSelector(el);
  }

  function sourceFromAttributes(el) {
    let cur = el;
    for (let depth = 0; cur && cur.nodeType === 1 && depth < 10; depth++, cur = cur.parentElement) {
      for (const attr of SOURCE_ATTRS) {
        const val = cur.getAttribute && cur.getAttribute(attr);
        if (!val) continue;
        if (attr === "data-astro-source-file") {
          const loc = cur.getAttribute("data-astro-source-loc");
          return loc ? `${val}:${loc}` : val;
        }
        return val;
      }
    }
    return "";
  }

  function formatDebugSource(src) {
    if (!src || !src.fileName) return "";
    let out = String(src.fileName);
    if (src.lineNumber != null) {
      out += `:${src.lineNumber}`;
      if (src.columnNumber != null) out += `:${src.columnNumber}`;
    }
    return out;
  }

  function parseReactDebugStack(stackObj) {
    const text = typeof stackObj === "string" ? stackObj : stackObj && stackObj.stack ? String(stackObj.stack) : "";
    if (!text) return "";
    const lines = text.split("\n");
    for (const rawLine of lines) {
      const line = rawLine.trim();
      if (!line || line === "Error" || line.startsWith("Error:")) continue;
      if (
        line.includes("node_modules") ||
        line.includes("/_next/") ||
        line.includes("turbopack") ||
        line.includes("react-dom") ||
        line.includes("react.development") ||
        line.includes("chunk-")
      ) {
        continue;
      }
      const m = line.match(/\((.+?):(\d+):(\d+)\)$/) || line.match(/at\s+(.+?):(\d+):(\d+)$/) || line.match(/@(.+?):(\d+):(\d+)$/);
      if (!m) continue;
      let file = m[1].replace(/^https?:\/\/[^/]+\//, "").replace(/^webpack-internal:\/\/\/\.?\//, "").replace(/^file:\/\//, "");
      file = file.split("?")[0];
      if (!file || file.startsWith("internal/") || file.startsWith("node:")) continue;
      return `${file}:${m[2]}`;
    }
    return "";
  }

  function fiberComponentName(fiber) {
    if (!fiber) return "";
    const t = fiber.type;
    if (!t || typeof t === "string") return "";
    let name = "";
    if (typeof t === "function") {
      name = t.displayName || t.name || "";
    } else if (typeof t === "object") {
      name =
        t.displayName ||
        (t.render && (t.render.displayName || t.render.name)) ||
        (t.type && (t.type.displayName || t.type.name)) ||
        "";
    }
    if (!name || IGNORED_COMPONENTS.has(name) || name.startsWith("_")) return "";
    return name;
  }

  function inspectFramework(el) {
    let source = sourceFromAttributes(el);
    let component = "";

    // Svelte: __svelte_meta.loc
    let cur = el;
    for (let depth = 0; cur && depth < 10; depth++, cur = cur.parentElement) {
      const meta = cur.__svelte_meta;
      if (meta && meta.loc && meta.loc.file) {
        if (!source) {
          source = meta.loc.line != null ? `${meta.loc.file}:${meta.loc.line}` : String(meta.loc.file);
        }
        break;
      }
    }

    // Vue 3: __vueParentComponent
    cur = el;
    for (let depth = 0; cur && depth < 10; depth++, cur = cur.parentElement) {
      const vc = cur.__vueParentComponent;
      if (vc && vc.type) {
        if (!component) component = vc.type.name || vc.type.__name || "";
        if (!source && vc.type.__file) source = String(vc.type.__file);
        if (source && component) break;
      }
    }

    // React: __reactFiber$*
    let fiber = null;
    cur = el;
    for (let depth = 0; cur && depth < 10; depth++, cur = cur.parentElement) {
      const keys = Object.keys(cur);
      for (const k of keys) {
        if (k.startsWith("__reactFiber$") || k.startsWith("__reactInternalInstance$")) {
          fiber = cur[k];
          break;
        }
      }
      if (fiber) break;
    }

    if (fiber) {
      // Check current fiber and walk _debugOwner / return chain.
      let f = fiber;
      for (let steps = 0; f && steps < 40; steps++) {
        if (!source && f._debugSource) {
          source = formatDebugSource(f._debugSource);
        }
        if (!component) {
          const name = fiberComponentName(f);
          if (name) component = name;
        }
        if (source && component) break;
        f = f._debugOwner || f.return;
      }
      if (!source) {
        f = fiber;
        for (let steps = 0; f && steps < 20; steps++) {
          if (f._debugStack) {
            source = parseReactDebugStack(f._debugStack);
            if (source) break;
          }
          f = f._debugOwner || f.return;
        }
      }
    }

    return { source, component };
  }

  function deepElementFromPoint(x, y) {
    let root = document;
    let el = root.elementFromPoint(x, y);
    while (el && el.shadowRoot && typeof el.shadowRoot.elementFromPoint === "function") {
      const next = el.shadowRoot.elementFromPoint(x, y);
      if (!next || next === el) break;
      el = next;
    }
    return el;
  }

  function rectOf(el) {
    const r = el.getBoundingClientRect();
    return { x: r.left, y: r.top, width: r.width, height: r.height };
  }

  function hit(x, y) {
    const el = deepElementFromPoint(x, y);
    if (!el || el.nodeType !== 1) return null;
    const { source, component } = inspectFramework(el);
    return {
      rect: rectOf(el),
      tag: el.tagName.toLowerCase(),
      text: elementText(el),
      selector: uniqueSelector(el),
      component,
      source,
    };
  }

  function isVisible(el, r) {
    if (r.width <= 0 || r.height <= 0) return false;
    const style = window.getComputedStyle(el);
    if (!style || style.display === "none" || style.visibility === "hidden" || style.opacity === "0") {
      return false;
    }
    return true;
  }

  function collectElements(root, out) {
    const walker = document.createTreeWalker(root, NodeFilter.SHOW_ELEMENT);
    let node = walker.nextNode();
    while (node) {
      if (!SKIP_TAGS.has(node.tagName)) {
        out.push(node);
        if (node.shadowRoot) collectElements(node.shadowRoot, out);
      }
      node = walker.nextNode();
    }
  }

  function lowestCommonAncestor(elements) {
    if (elements.length === 0) return null;
    const chains = elements.map((el) => {
      const chain = [];
      let cur = el;
      while (cur && cur.nodeType === 1) {
        chain.unshift(cur);
        cur = cur.parentElement;
      }
      return chain;
    });
    let lca = null;
    const minLen = Math.min(...chains.map((c) => c.length));
    for (let i = 0; i < minLen; i++) {
      const candidate = chains[0][i];
      if (chains.every((c) => c[i] === candidate)) {
        lca = candidate;
      } else {
        break;
      }
    }
    return lca;
  }

  function region(rect) {
    const rx1 = rect.x;
    const ry1 = rect.y;
    const rx2 = rect.x + rect.width;
    const ry2 = rect.y + rect.height;

    const all = [];
    if (document.body) collectElements(document.body, all);

    const matched = [];
    for (const el of all) {
      const r = el.getBoundingClientRect();
      if (!isVisible(el, r)) continue;
      const ix1 = Math.max(rx1, r.left);
      const iy1 = Math.max(ry1, r.top);
      const ix2 = Math.min(rx2, r.right);
      const iy2 = Math.min(ry2, r.bottom);
      const iw = ix2 - ix1;
      const ih = iy2 - iy1;
      if (iw <= 0 || ih <= 0) continue;
      const area = r.width * r.height;
      if (area <= 0) continue;
      if ((iw * ih) / area < 0.5) continue;
      matched.push({ el, r });
    }

    // Remove ancestor elements when one of their descendants is also matched.
    const matchedSet = new Set(matched.map((m) => m.el));
    const pruned = matched.filter(({ el }) => {
      for (const other of matchedSet) {
        if (other !== el && el.contains(other)) return false;
      }
      return true;
    });

    // Sort in visual reading order (top-to-bottom, left-to-right).
    pruned.sort((a, b) => {
      const dy = Math.round(a.r.top / 8) - Math.round(b.r.top / 8);
      if (dy !== 0) return dy;
      return a.r.left - b.r.left;
    });

    const top = pruned.slice(0, MAX_REGION_ITEMS);
    let lca = lowestCommonAncestor(top.map((m) => m.el));
    if (!lca) {
      lca = deepElementFromPoint(rx1 + rect.width / 2, ry1 + rect.height / 2);
    }

    const items = top.map(({ el }) => {
      const { source, component } = inspectFramework(el);
      return {
        tag: el.tagName.toLowerCase(),
        text: elementText(el, 80),
        selector: uniqueSelector(el),
        component,
        source,
      };
    });

    return {
      rect: { x: rx1, y: ry1, width: rect.width, height: rect.height },
      ancestorSelector: lca ? compactSelector(lca) : "",
      items,
    };
  }

  window.__tetherAnnotate = { hit, region };
})();
