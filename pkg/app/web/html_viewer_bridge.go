package web

import (
	"encoding/json"
	"fmt"
)

const htmlViewerBridge = `(function(config) {
  "use strict";
  const VERSION = 1;
  const MAX_EXPORT_BYTES = 32 * 1024 * 1024;
  const RATE_WINDOW_MS = 60000;
  const RATE_LIMIT = 4;
  let sequence = 0;
  let acknowledged = false;
  let preparingDownload = false;
  let pendingDownload = null;
  const recentDownloads = [];
  const completed = new Set();
  const completedOrder = [];
  function requestId() { sequence += 1; return config.viewerId + ":" + sequence; }
  function envelope(type, payload, id) {
    return Object.assign({ version: VERSION, nonce: config.nonce, viewerId: config.viewerId,
      notePath: config.notePath, requestId: id || requestId(), type: type }, payload || {});
  }
  function send(type, payload, id, transfer) {
    if (parent === window) throw new Error("Rhizome viewer controls require an application parent");
    parent.postMessage(envelope(type, payload, id), "*", transfer || []);
  }
  function resolveTarget(target) {
    try { return new URL(String(target), document.baseURI).href; } catch (_) { return ""; }
  }
  function rememberCompleted(id) {
    completed.add(id); completedOrder.push(id);
    while (completedOrder.length > 128) completed.delete(completedOrder.shift());
  }
  function checkRate() {
    const now = Date.now();
    while (recentDownloads.length && now - recentDownloads[0] > RATE_WINDOW_MS) recentDownloads.shift();
    if (recentDownloads.length >= RATE_LIMIT) throw new Error("download request limit reached; wait before trying again");
    recentDownloads.push(now);
  }
  function validDownloadLabel(value, maxLength) {
    return value.length <= maxLength && !/[\u0000-\u001f\u007f]/.test(value);
  }
  async function exportBytes(filename, mediaType, value) {
    if (!acknowledged) throw new Error("Rhizome viewer is not connected to its application parent");
    if (preparingDownload || pendingDownload) throw new Error("another download is already awaiting a response");
    preparingDownload = true;
    try {
      checkRate();
      if (value instanceof Blob && value.size > MAX_EXPORT_BYTES) throw new RangeError("download exceeds the 32 MiB limit");
      if (typeof value === "string" && value.length > MAX_EXPORT_BYTES) throw new RangeError("download exceeds the 32 MiB limit");
      if (value instanceof ArrayBuffer && value.byteLength > MAX_EXPORT_BYTES) throw new RangeError("download exceeds the 32 MiB limit");
      if (ArrayBuffer.isView(value) && value.byteLength > MAX_EXPORT_BYTES) throw new RangeError("download exceeds the 32 MiB limit");
      let bytes;
      if (value instanceof Blob) bytes = new Uint8Array(await value.arrayBuffer());
      else if (typeof value === "string") bytes = new TextEncoder().encode(value);
      else if (value instanceof ArrayBuffer) bytes = new Uint8Array(value);
      else if (ArrayBuffer.isView(value)) bytes = new Uint8Array(value.buffer, value.byteOffset, value.byteLength);
      else throw new TypeError("download bytes must be a string, Blob, ArrayBuffer, or typed array");
      if (bytes.byteLength > MAX_EXPORT_BYTES) throw new RangeError("download exceeds the 32 MiB limit");
      const requestedFilename = String(filename || "download");
      const requestedMediaType = String(mediaType || "application/octet-stream");
      if (!validDownloadLabel(requestedFilename, 512) || !validDownloadLabel(requestedMediaType, 200)) {
        throw new TypeError("download filename or media type is invalid");
      }
      const id = requestId();
      const transferred = bytes.byteOffset === 0 && bytes.byteLength === bytes.buffer.byteLength ? bytes.buffer : bytes.slice().buffer;
      return await new Promise(function(resolve, reject) {
        pendingDownload = { id: id, resolve: resolve, reject: reject };
        send("download", { filename: requestedFilename, mediaType: requestedMediaType, size: bytes.byteLength, encoding: "arrayBuffer", data: transferred }, id, [transferred]);
      });
    } finally {
      preparingDownload = false;
    }
  }
  function requestNavigation(type, target) {
    const authored = String(target);
    send(type, { target: authored, resolved: resolveTarget(authored) });
  }
  // Citation capture (docs/design/chat-citations.md): the frame proposes what
  // the person selected or pointed at; the host draws the controls, owns the
  // note's identity, and attaches only when the person activates them.
  const CITE_TEXT = 8000;
  const CITE_CONTEXT = 64;
  const CITE_DESCRIPTOR = 16384;
  const CITE_EDITABLE = 'input, textarea, select, [contenteditable]:not([contenteditable="false"]), [role="textbox"], [role="searchbox"], [role="combobox"]';
  const CITE_CHROME = '[role="toolbar"], [role="menu"], [role="menubar"], [role="tablist"], [role="tree"], [role="dialog"], [data-cite-exclude], [hidden], [inert], [aria-hidden="true"]';
  const CITE_BLOCK = 'tr, [role="row"], li, [role="listitem"], figure, [role="figure"], blockquote, pre, p, h1, h2, h3, h4, h5, h6, dt, dd, img[alt], svg[aria-label], canvas[aria-label], [role="img"][aria-label], article, [role="article"]';
  const CITE_HEADING = 'h1, h2, h3, h4, h5, h6, [role="heading"]';
  const CITE_CELL = 'th, td, [role="cell"], [role="gridcell"], [role="columnheader"], [role="rowheader"]';
  const CITE_CONTROL = 'button, [role="button"], [role="tab"], [role="menuitem"], [role="option"], label';
  const CITE_CARD_BUTTON = 'button:not([role]), button[role="button"], [role="button"]';
  const CITE_CARD_BLOCK = 'h1, h2, h3, h4, h5, h6, p, dl, ul, ol, article, [data-record-key]';
  let citePicking = false;
  let citeOffered = false;
  let citeTimer = 0;
  let citeHovered = null;
  let citeSequence = 0;
  let citeLayout = 0;
  let citeActiveKeys = [];
  const citeKeys = new WeakMap();
  const citePicked = new Map();
  function citeElement(node) { return !node ? null : node.nodeType === 1 ? node : node.parentElement; }
  function citeSquash(value) { return String(value || "").replace(/\s+/g, " ").trim(); }
  function citeRead(element) { return citeSquash(element.innerText === undefined ? element.textContent : element.innerText); }
  function citeClip(value, max) { return value.length > max ? value.slice(0, max - 1) + "…" : value; }
  function citeVisible(element) {
    return !!element && !element.closest('[hidden], [inert], [aria-hidden="true"]') && (element.checkVisibility
      ? element.checkVisibility({ visibilityProperty: true })
      : getComputedStyle(element).display !== "none" && getComputedStyle(element).visibility !== "hidden" && !!element.getClientRects().length);
  }
  function citeCardControl(control) {
    if (!control || !control.matches(CITE_CARD_BUTTON)) return false;
    if (Array.prototype.some.call(control.querySelectorAll(CITE_CARD_BLOCK), function(child) {
      return citeVisible(child) && (citeRead(child).length > 0 || child.hasAttribute("data-record-key"));
    })) return true;
    const children = Array.prototype.filter.call(control.children, function(child) {
      return citeVisible(child) && citeRead(child).length > 0;
    });
    if (children.length < 2) return false;
    const style = getComputedStyle(control);
    if (style.display === "flex" || style.display === "inline-flex") return style.flexDirection.indexOf("column") === 0;
    if (style.display === "grid" || style.display === "inline-grid") {
      const rects = children.map(function(child) { return child.getBoundingClientRect(); }).filter(function(r) { return r.width > 0 || r.height > 0; });
      return rects.length >= 2 && rects.slice(1).some(function(r) { return r.top >= rects[0].bottom - 1; });
    }
    return children.filter(function(child) {
      const d = getComputedStyle(child).display;
      return d.indexOf("inline") !== 0 && d !== "contents" && d !== "none";
    }).length >= 2;
  }
  function citeExcludedByNav(element) {
    const nav = element.closest("nav");
    if (!nav) return false;
    const declared = element.closest("[data-rhizome-cite]");
    if (declared && nav.contains(declared)) return false;
    const control = element.closest(CITE_CONTROL);
    if (control && nav.contains(control) && citeCardControl(control)) return false;
    return true;
  }
  function citeExcluded(element) {
    return !element || !element.isConnected || !!element.closest(CITE_EDITABLE) ||
      !!element.closest(CITE_CHROME) || citeExcludedByNav(element) || (element.checkVisibility
        ? !element.checkVisibility({ visibilityProperty: true })
        : getComputedStyle(element).visibility === "hidden" || !element.getClientRects().length);
  }
  function citeName(element) { return citeSquash(element.getAttribute("aria-label") || element.getAttribute("alt") || element.getAttribute("title") || ""); }
  function citeRect(box) { return [box.left, box.top, box.width, box.height]; }
  function citeHeading(element) {
    let budget = 400;
    for (let node = element; node && node !== document.body && budget > 0; node = node.parentElement) {
      for (let sibling = node.previousElementSibling; sibling && budget > 0; sibling = sibling.previousElementSibling, budget -= 1) {
        const found = sibling.matches(CITE_HEADING) ? [sibling] : sibling.querySelectorAll(CITE_HEADING);
        const text = found.length ? citeCellText(found[found.length - 1]) : "";
        if (text) return citeClip(text, 200);
      }
    }
    const table = element.closest("table");
    const caption = table && table.querySelector("caption");
    return caption ? citeClip(citeRead(caption), 200) : "";
  }
  function citeCells(row) { return Array.prototype.filter.call(row.children, function(cell) { return cell.matches(CITE_CELL); }); }
  function citeCellText(cell) {
    if (!cell.querySelector(CITE_CONTROL)) return citeRead(cell);
    const copy = cell.cloneNode(true);
    copy.querySelectorAll(CITE_CONTROL).forEach(function(control) { control.remove(); });
    return citeSquash(copy.textContent) || citeRead(cell);
  }
  function citeContent(element) {
    const values = element.matches('tr, [role="row"]') ? citeCells(element).map(citeCellText) : [];
    if (values.length) {
      const table = element.closest('table, [role="table"], [role="grid"], [role="treegrid"]');
      const header = table && (table.querySelector("thead tr") || Array.prototype.find.call(table.querySelectorAll('[role="row"]'), function(row) {
        return citeCells(row).some(function(cell) { return cell.matches('[role="columnheader"]'); });
      }));
      const names = header && header !== element ? citeCells(header).map(function(cell) { return cell.getAttribute("aria-label") || citeCellText(cell); }) : [];
      const named = names.length === values.length && names.some(Boolean);
      return { label: values.find(Boolean) || "", text: named ? names.map(function(name, index) { return name ? name + ": " + values[index] : values[index]; }).filter(Boolean).join("\n") : values.join(" | ") };
    }
    if (element.matches('figure, [role="figure"]')) {
      const caption = element.querySelector("figcaption");
      const pictured = element.querySelector('img[alt], svg[aria-label], canvas[aria-label], [role="img"]');
      const label = (caption && citeRead(caption)) || (pictured && citeName(pictured)) || citeRead(element);
      return { label: label, text: citeRead(element) || label };
    }
    if (element.matches('img, svg, canvas, [role="img"]')) return { label: citeName(element), text: citeName(element) };
    return { label: citeRead(element), text: citeRead(element) };
  }
  function citeTarget(node) {
    const element = citeElement(node);
    if (citeExcluded(element)) return null;
    const declared = element.closest("[data-rhizome-cite]");
    if (declared) return declared;
    const block = element.closest(CITE_BLOCK);
    const control = element.closest(CITE_CONTROL);
    if (control && citeCardControl(control) && (!block || control.contains(block))) return control;
    if (block && (citeRead(block) || citeName(block))) return block;
    if (control) return null;
    for (let box = element; box && box !== document.documentElement; box = box.parentElement) {
      const display = getComputedStyle(box).display;
      const length = citeRead(box).length;
      if (display !== "inline" && display !== "contents" && length > 0 && length <= 2000) return box;
    }
    return null;
  }
  function citeOffer(phase, element) {
    if (!element) { send("cite-target", { phase: "leave" }); return; }
    if (!citeKeys.has(element)) { citeSequence += 1; citeKeys.set(element, String(citeSequence)); }
    const content = citeContent(element);
    const payload = { phase: phase, key: citeKeys.get(element), label: citeClip(citeSquash(content.label), 120),
      text: citeClip(content.text, CITE_TEXT), heading: citeHeading(element), rect: citeRect(element.getBoundingClientRect()) };
    const descriptor = element.getAttribute("data-rhizome-cite");
    if (descriptor && descriptor.length <= CITE_DESCRIPTOR) payload.descriptor = descriptor;
    if (phase === "pick") citePicked.set(payload.key, element);
    send("cite-target", payload);
  }
  function citeMeasurePicked() {
    citeLayout = 0;
    if (!citePicking) return;
    for (const key of citeActiveKeys) {
      const element = citePicked.get(key);
      let rect = null;
      if (!citeExcluded(element)) {
        const box = element.getBoundingClientRect();
        const left = Math.max(0, box.left);
        const top = Math.max(0, box.top);
        const right = Math.min(innerWidth, box.right);
        const bottom = Math.min(innerHeight, box.bottom);
        if (right > left && bottom > top) rect = [left, top, right - left, bottom - top];
      }
      send("cite-layout", { key: key, rect: rect });
    }
  }
  function citeScheduleLayout() {
    if (citePicking && citeActiveKeys.length && !citeLayout) citeLayout = requestAnimationFrame(citeMeasurePicked);
  }
  const citeVisibility = new MutationObserver(citeScheduleLayout);
  function citeHover(event) {
    if (!citePicking) return;
    const target = citeTarget(event.target);
    if (target === citeHovered) return;
    citeHovered = target;
    try { citeOffer(target ? "hover" : "leave", target); } catch (_) {}
  }
  function citePick(event) {
    if (!citePicking || event.button !== 0) return false;
    const selection = document.getSelection();
    if (selection && !selection.isCollapsed && selection.toString().trim()) return false;
    const target = citeTarget(event.target);
    if (!target) return false;
    event.preventDefault();
    event.stopImmediatePropagation();
    citeHovered = target;
    try { citeOffer("pick", target); } catch (_) {}
    return true;
  }
  function citeSelection() {
    citeTimer = 0;
    const selection = document.getSelection();
    let payload = null;
    if (selection && selection.rangeCount && !selection.isCollapsed) {
      const range = selection.getRangeAt(0);
      const start = citeElement(range.startContainer);
      const text = selection.toString();
      if (text.trim() && !citeExcluded(start) && !citeExcluded(citeElement(range.endContainer))) {
        const common = citeElement(range.commonAncestorContainer);
        const block = common && (common.closest('tr, [role="row"], [data-rhizome-cite]') || common.closest(CITE_BLOCK + ", td, th, section, div")) || document.body;
        const before = document.createRange();
        before.selectNodeContents(block);
        before.setEnd(range.startContainer, range.startOffset);
        const after = document.createRange();
        after.selectNodeContents(block);
        after.setStart(range.endContainer, range.endOffset);
        const rects = range.getClientRects();
        payload = { text: citeClip(text, CITE_TEXT), prefix: citeSquash(before.toString()).slice(-CITE_CONTEXT),
          suffix: citeSquash(after.toString()).slice(0, CITE_CONTEXT), heading: start.closest(CITE_HEADING) ? "" : citeHeading(start),
          rect: citeRect(rects.length ? rects[rects.length - 1] : range.getBoundingClientRect()) };
      }
    }
    if (payload && selection && (selection.toString().length > CITE_TEXT || new TextEncoder().encode(selection.toString()).length > 16384)) payload.tooLong = true;
    if (!payload && !citeOffered) return;
    citeOffered = !!payload;
    try { send("cite-selection", payload || { text: "" }); } catch (_) {}
  }
  function citeSchedule() { clearTimeout(citeTimer); citeTimer = setTimeout(citeSelection, 80); }
  document.addEventListener("selectionchange", citeSchedule);
  addEventListener("mouseover", citeHover, true);
  addEventListener("focusin", function(event) {
    // A click focuses the nearest focusable container; only keyboard focus points at an item.
    let keyboard = false;
    try { keyboard = event.target.matches(":focus-visible"); } catch (_) {}
    if (keyboard) citeHover(event);
  }, true);
  addEventListener("scroll", function() {
    if (citeOffered) citeSchedule();
    if (citeHovered) { citeHovered = null; try { citeOffer("leave", null); } catch (_) {} }
    citeScheduleLayout();
  }, true);
  addEventListener("resize", citeScheduleLayout);
  addEventListener("keydown", function(event) {
    const editing = event.target && event.target.closest && event.target.closest(CITE_EDITABLE);
    let key = "";
    if (citePicking && event.key === "Escape") key = "Escape";
    else if (citePicking && event.key === "Enter" && !editing && !event.isComposing) key = "Enter";
    else if (!citePicking && citeOffered && event.key === "Tab" && !event.shiftKey && !event.altKey && !event.metaKey && !event.ctrlKey && !editing) key = "Tab";
    if (!key) return;
    event.preventDefault();
    event.stopImmediatePropagation();
    try { send("cite-key", { key: key }); } catch (_) {}
  }, true);
  Object.defineProperty(window, "rhizome", { configurable: false, enumerable: true, writable: false, value: Object.freeze({
    version: VERSION,
    currentNote: Object.freeze({ path: config.notePath }),
    open: function(target) { requestNavigation("navigate", target); },
    openExternal: function(target) { requestNavigation("external", target); },
    download: exportBytes
  }) });
  addEventListener("message", function(event) {
    const data = event.data;
    if (event.source !== parent || !data || data.version !== VERSION || data.nonce !== config.nonce || data.viewerId !== config.viewerId || data.notePath !== config.notePath) return;
    if (data.type === "ack") { acknowledged = true; return; }
    if (data.type === "cite-pick" && typeof data.active === "boolean" && Array.isArray(data.keys)) {
      citePicking = data.active;
      citeActiveKeys = data.keys;
      if (!citePicking) citeHovered = null;
      if (!citePicking && !citeActiveKeys.length) citePicked.clear();
      citeVisibility.disconnect();
      if (citePicking && citeActiveKeys.length)
        citeVisibility.observe(document, { subtree: true, childList: true, attributes: true,
          attributeFilter: ["hidden", "inert", "aria-hidden", "style", "class"] });
      citeScheduleLayout();
      return;
    }
    if (data.type === "set-fragment" && typeof data.fragment === "string") {
      const next = data.fragment ? "#" + encodeURIComponent(data.fragment.replace(/^#/, "")) : "";
      if (location.hash !== next) history.replaceState(null, "", location.pathname + location.search + next);
      const target = data.fragment && document.getElementById(data.fragment.replace(/^#/, ""));
      if (target) target.scrollIntoView({ block: "start" });
      return;
    }
    if (data.type === "download-result" && pendingDownload && data.requestId === pendingDownload.id && !completed.has(data.requestId)) {
      const pending = pendingDownload; pendingDownload = null; rememberCompleted(data.requestId);
      if (data.ok) pending.resolve(data.requestId); else pending.reject(new Error(String(data.message || "download canceled")));
    }
  });
  addEventListener("click", function(event) {
    if (citePick(event)) return;
    if (event.defaultPrevented || event.button !== 0) return;
    const anchor = event.target && event.target.closest ? event.target.closest("a[href]") : null;
    if (!anchor) return;
    const authored = anchor.getAttribute("href") || "";
    if (anchor.hasAttribute("download") && (authored.startsWith("blob:") || authored.startsWith("data:"))) {
      event.preventDefault();
      fetch(anchor.href).then(function(response) { return response.blob(); }).then(function(blob) {
        return exportBytes(anchor.getAttribute("download") || "download", blob.type, blob);
      }).catch(function(error) { try { send("error", { scope: "download", message: String(error) }); } catch (_) {} });
      return;
    }
    event.preventDefault();
    send("navigate", { target: authored, resolved: resolveTarget(authored), beside: !!(event.metaKey || event.ctrlKey) });
  }, true);
  addEventListener("error", function(event) { try { send("error", { scope: "resource", message: String(event.message || "Resource failed to load") }); } catch (_) {} }, true);
  function ready() { try { send("ready", { href: location.pathname + location.search + location.hash }); } catch (_) {} }
  if (document.readyState === "loading") addEventListener("DOMContentLoaded", ready, { once: true });
  else queueMicrotask(ready);
})`

func injectHTMLViewerBootstrap(source []byte, offset int, grant htmlViewerGrant) ([]byte, error) {
	if offset < 0 || offset > len(source) {
		return nil, fmt.Errorf("HTML viewer bootstrap offset is outside source")
	}
	config, err := json.Marshal(map[string]string{
		"viewerId": grant.id,
		"nonce":    grant.nonce,
		"notePath": grant.notePath,
	})
	if err != nil {
		return nil, fmt.Errorf("encode HTML viewer bootstrap: %w", err)
	}
	bootstrap := []byte("<script>" + htmlViewerBridge + "(" + string(config) + ");</script>")
	out := make([]byte, 0, len(source)+len(bootstrap))
	out = append(out, source[:offset]...)
	out = append(out, bootstrap...)
	out = append(out, source[offset:]...)
	return out, nil
}
