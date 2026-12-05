/* ==========================================================================
   SPEC-0144 v5 Executive Review Report — Shared Interactive Behavior
   Theme persistence (localStorage), Lightbox modal, copyable code snippets.
   ========================================================================== */
(function () {
  "use strict";

  const STORAGE_KEY = "rhizome-spec0144-report-appearance";

  function applyTheme(mode) {
    const resolved = mode === "dark" ? "dark" : "light";
    document.documentElement.setAttribute("data-appearance", resolved);
    const btn = document.getElementById("themeToggleBtn");
    if (btn) {
      btn.setAttribute("aria-pressed", String(resolved === "dark"));
      btn.textContent = resolved === "dark" ? "☀ Light" : "☾ Dark";
    }
  }

  function initTheme() {
    let saved = null;
    try {
      saved = localStorage.getItem(STORAGE_KEY);
    } catch {
      // ignore storage restriction under strict file:// policies
    }
    if (saved !== "light" && saved !== "dark") {
      saved = window.matchMedia && window.matchMedia("(prefers-color-scheme: dark)").matches
        ? "dark"
        : "light";
    }
    applyTheme(saved);

    const btn = document.getElementById("themeToggleBtn");
    if (btn) {
      btn.addEventListener("click", function () {
        const current = document.documentElement.getAttribute("data-appearance");
        const next = current === "dark" ? "light" : "dark";
        applyTheme(next);
        try {
          localStorage.setItem(STORAGE_KEY, next);
        } catch {
          // ignore
        }
      });
    }
  }

  function initLightbox() {
    const triggers = document.querySelectorAll("[data-lightbox-src]");
    if (!triggers.length) return;

    const modal = document.createElement("div");
    modal.className = "lightbox";
    modal.setAttribute("role", "dialog");
    modal.setAttribute("aria-modal", "true");
    modal.setAttribute("aria-label", "Screenshot zoom viewer");
    modal.innerHTML = [
      '<div class="lightbox-inner">',
      '  <div class="lightbox-bar">',
      '    <span id="lbCaption"></span>',
      '    <button type="button" class="lightbox-close" id="lbClose">Close (Esc)</button>',
      '  </div>',
      '  <div id="lbSlot"></div>',
      '</div>',
    ].join("\n");
    document.body.appendChild(modal);

    const slotEl = modal.querySelector("#lbSlot");
    const capEl = modal.querySelector("#lbCaption");
    const closeBtn = modal.querySelector("#lbClose");
    let lastFocus = null;

    function openLightbox(src, caption) {
      lastFocus = document.activeElement;
      const imgEl = document.createElement("img");
      imgEl.src = src;
      imgEl.alt = caption || "Screenshot preview";
      slotEl.replaceChildren(imgEl);
      capEl.textContent = caption || "";
      modal.classList.add("is-open");
      closeBtn.focus();
    }

    function closeLightbox() {
      modal.classList.remove("is-open");
      slotEl.replaceChildren();
      if (lastFocus && typeof lastFocus.focus === "function") lastFocus.focus();
    }

    triggers.forEach(function (el) {
      el.setAttribute("tabindex", "0");
      el.setAttribute("role", "button");
      const open = function () {
        openLightbox(
          el.getAttribute("data-lightbox-src"),
          el.getAttribute("data-lightbox-caption"),
        );
      };
      el.addEventListener("click", open);
      el.addEventListener("keydown", function (e) {
        if (e.key === "Enter" || e.key === " ") {
          e.preventDefault();
          open();
        }
      });
    });

    closeBtn.addEventListener("click", closeLightbox);
    modal.addEventListener("click", function (e) {
      if (e.target === modal) closeLightbox();
    });
    document.addEventListener("keydown", function (e) {
      if (e.key === "Escape" && modal.classList.contains("is-open")) {
        closeLightbox();
      }
    });
  }

  document.addEventListener("DOMContentLoaded", function () {
    initTheme();
    initLightbox();
  });
})();
