(() => {
  if (window.parent === window || window.__tetherForwardBridge) return;
  window.__tetherForwardBridge = true;

  function navFlags() {
    const nav = window.navigation;
    if (nav && typeof nav.canGoBack === "boolean") {
      return { canGoBack: nav.canGoBack, canGoForward: Boolean(nav.canGoForward) };
    }
    return { canGoBack: window.history.length > 1, canGoForward: true };
  }

  function postLocation() {
    const { canGoBack, canGoForward } = navFlags();
    window.parent.postMessage(
      {
        tether: 1,
        type: "location",
        url: window.location.href,
        title: document.title || "",
        canGoBack,
        canGoForward,
      },
      "*",
    );
  }

  const origPushState = window.history.pushState.bind(window.history);
  window.history.pushState = function (...args) {
    const ret = origPushState(...args);
    postLocation();
    return ret;
  };

  const origReplaceState = window.history.replaceState.bind(window.history);
  window.history.replaceState = function (...args) {
    const ret = origReplaceState(...args);
    postLocation();
    return ret;
  };

  window.addEventListener("popstate", postLocation);
  window.addEventListener("hashchange", postLocation);
  window.addEventListener("DOMContentLoaded", () => {
    postLocation();
    const titleEl = document.querySelector("title");
    if (titleEl && typeof MutationObserver !== "undefined") {
      new MutationObserver(postLocation).observe(titleEl, { childList: true, characterData: true, subtree: true });
    }
  });
  window.addEventListener("load", postLocation);

  window.addEventListener("message", (e) => {
    if (e.source !== window.parent) return;
    const msg = e.data;
    if (!msg || msg.tether !== 1) return;
    switch (msg.op) {
      case "hit": {
        const result = window.__tetherAnnotate ? window.__tetherAnnotate.hit(msg.x, msg.y) : null;
        window.parent.postMessage({ tether: 1, id: msg.id, result }, "*");
        break;
      }
      case "region": {
        const result = window.__tetherAnnotate ? window.__tetherAnnotate.region(msg.rect) : null;
        window.parent.postMessage({ tether: 1, id: msg.id, result }, "*");
        break;
      }
      case "back":
        window.history.back();
        break;
      case "forward":
        window.history.forward();
        break;
      case "reload":
        window.location.reload();
        break;
      case "location":
        postLocation();
        break;
    }
  });

  postLocation();
})();
