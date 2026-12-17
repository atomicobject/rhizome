(() => {
  "use strict";

  const MAX_STALE_RETRIES = 2;
  const RECONNECT_DELAY_MS = 300;
  const NOTE_HANDLE_RE = /^n_[0-9a-f]{32}_([0-9a-f]{32})$/;
  const STABLE_HANDLE_RE = /^s_([0-9a-f]{32})$/;

  const el = {
    app: document.querySelector('[data-testid="hosted-app"]'),
    readonlyBadge: document.querySelector('[data-testid="readonly-badge"]'),
    generationStatus: document.querySelector('[data-testid="generation-status"]'),
    streamStatus: document.querySelector('[data-testid="stream-status"]'),
    streamLabel: document.querySelector('[data-testid="stream-label"]'),
    refreshButton: document.querySelector('[data-testid="refresh-button"]'),
    staleBanner: document.querySelector('[data-testid="stale-banner"]'),
    accessDenied: document.querySelector('[data-testid="access-denied"]'),
    searchForm: document.querySelector('[data-testid="search-form"]'),
    searchInput: document.querySelector('[data-testid="search-input"]'),
    searchSubmit: document.querySelector('[data-testid="search-submit"]'),
    searchSummary: document.querySelector('[data-testid="search-summary"]'),
    searchResults: document.querySelector('[data-testid="search-results"]'),
    noteViewer: document.querySelector('[data-testid="note-viewer"]'),
    noteMeta: document.querySelector('[data-testid="note-meta"]'),
    selectedHandle: document.querySelector('[data-testid="selected-handle"]'),

    noteGeneration: document.querySelector('[data-testid="note-generation"]'),
    noteRemoved: document.querySelector('[data-testid="note-removed"]'),
    noteStale: document.querySelector('[data-testid="note-stale"]'),
    emptyState: document.querySelector('[data-testid="empty-state"]'),
    noteContent: document.querySelector('[data-testid="note-content"]'),
  };

  const state = {
    access: "loading", // "loading" | "authorized" | "forbidden" | "unauthenticated"
    capabilities: null,
    generation: null,
    revision: "",
    stale: false,
    reason: "",
    transientStaleMessage: "",
    stream: "connecting", // "connecting" | "open" | "reconnecting" | "closed"
    activeQuery: "",
    results: [], // Array<{handle: string, stableHandle: string}>
    selectedHandle: "",
    selectedStableHandle: "",
    noteState: "idle", // "idle" | "loading" | "loaded" | "removed" | "stale" | "forbidden" | "error"
    noteGeneration: null,
    noteMessage: "",
    searchSeq: 0,
    readSeq: 0,
    searchAbort: null,
    readAbort: null,
    eventSource: null,
    reconnectTimer: null,
  };

  function stableHandleFor(handle) {
    if (typeof handle !== "string") return "";
    const noteMatch = NOTE_HANDLE_RE.exec(handle);
    if (noteMatch) return `s_${noteMatch[1]}`;
    const stableMatch = STABLE_HANDLE_RE.exec(handle);
    if (stableMatch) return handle;
    return "";
  }

  function clearChildren(node) {
    while (node.firstChild) {
      node.removeChild(node.firstChild);
    }
  }

  function shortRevision(rev) {
    if (!rev) return "empty";
    return rev.length > 12 ? rev.slice(0, 12) : rev;
  }

  function setStreamState(nextState) {
    state.stream = nextState;
    el.app.dataset.streamState = nextState;
    el.streamStatus.dataset.state = nextState;
    const labels = {
      connecting: "Connecting",
      open: "Live",
      reconnecting: "Reconnecting",
      closed: "Disconnected",
    };
    el.streamLabel.textContent = labels[nextState] || nextState;
  }

  function updateStatusChrome() {
    el.app.dataset.accessState = state.access;
    el.app.dataset.generation = state.generation === null ? "" : String(state.generation);
    el.app.dataset.revision = state.revision;
    el.app.dataset.stale = state.stale ? "true" : "false";

    if (state.access === "authorized" && state.generation !== null) {
      el.generationStatus.textContent = `Gen ${state.generation} · ${shortRevision(state.revision)}`;
    } else if (state.access === "forbidden") {
      el.generationStatus.textContent = "Access denied";
    } else if (state.access === "unauthenticated") {
      el.generationStatus.textContent = "Session required";
    } else {
      el.generationStatus.textContent = "Connecting…";
    }

    const canSearch =
      state.access === "authorized" &&
      state.capabilities &&
      state.capabilities.readOnly === true &&
      state.capabilities.controls &&
      state.capabilities.controls.search === true;
    el.searchInput.disabled = !canSearch;
    el.searchSubmit.disabled = !canSearch;

    const staleText = state.transientStaleMessage || (state.stale ? (state.reason || "Revision is stale; showing last published generation.") : "");
    if ((state.access === "authorized" || state.access === "loading") && staleText) {
      el.staleBanner.textContent = `Stale revision: ${staleText}`;
      el.staleBanner.hidden = false;
    } else {
      el.staleBanner.textContent = "";
      el.staleBanner.hidden = true;
    }
  }

  function renderResultsList() {
    clearChildren(el.searchResults);
    if (state.access !== "authorized") {
      el.searchSummary.textContent = "";
      return;
    }
    if (!state.activeQuery) {
      el.searchSummary.textContent =
        state.generation === null
          ? "Waiting for revision…"
          : `Ready · gen ${state.generation}`;
      return;
    }
    const count = state.results.length;
    el.searchSummary.textContent =
      count === 0
        ? `No matching notes · gen ${state.generation}`
        : `${count} ${count === 1 ? "result" : "results"} · gen ${state.generation}`;

    for (const item of state.results) {
      const li = document.createElement("li");
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "result-item-btn";
      btn.dataset.testid = "search-result";
      btn.dataset.handle = item.handle;
      btn.dataset.stableHandle = item.stableHandle;
      const isSelected = Boolean(
        state.selectedStableHandle && item.stableHandle === state.selectedStableHandle
      );
      btn.setAttribute("aria-current", isSelected ? "true" : "false");

      const handleLine = document.createElement("span");
      handleLine.className = "result-handle";
      const parts = (item.path || "").split("/");
      const file = parts.pop();
      handleLine.textContent = file ? file.replace(/\.md$/i, "").replaceAll("-", " ") : "Note " + (el.searchResults.childElementCount + 1);

      const stableLine = document.createElement("span");
      stableLine.className = "result-stable";
      stableLine.textContent = parts.join(" / ");

      btn.appendChild(handleLine);
      if (stableLine.textContent) btn.appendChild(stableLine);
      btn.addEventListener("click", () => {
        if (state.access !== "authorized" || state.generation === null) return;
        state.selectedHandle = item.handle;
        state.selectedStableHandle = item.stableHandle;
        renderResultsList();
        void openNote(item.stableHandle, state.generation, 0);
      });
      li.appendChild(btn);
      el.searchResults.appendChild(li);
    }
  }

  function renderNoteState() {
    el.noteViewer.dataset.noteState = state.noteState;
    el.noteViewer.dataset.handle = state.selectedHandle;
    el.noteViewer.dataset.stableHandle = state.selectedStableHandle;
    el.noteViewer.dataset.generation =
      state.noteGeneration === null ? "" : String(state.noteGeneration);

    el.noteRemoved.hidden = true;
    el.noteRemoved.textContent = "";
    el.noteStale.hidden = true;
    el.noteStale.textContent = "";
    el.emptyState.hidden = true;
    el.noteContent.hidden = true;
    el.noteMeta.hidden = true;

    if (state.access !== "authorized") {
      clearChildren(el.noteContent);
      return;
    }

    if (state.selectedStableHandle && state.noteState !== "idle") {
      el.selectedHandle.textContent = state.path || "Published note";

      el.noteGeneration.textContent =
        state.noteGeneration === null ? "" : `gen ${state.noteGeneration}`;
      el.noteMeta.hidden = false;
    }

    if (state.noteState === "idle") {
      clearChildren(el.noteContent);
      el.emptyState.hidden = false;
    } else if (state.noteState === "loading") {
      el.noteContent.hidden = false;
    } else if (state.noteState === "loaded") {
      el.noteContent.hidden = false;
    } else if (state.noteState === "removed") {
      clearChildren(el.noteContent);
      el.noteRemoved.textContent =
        state.noteMessage || `This note was removed in generation ${state.generation}.`;
      el.noteRemoved.hidden = false;
    } else if (state.noteState === "stale" || state.noteState === "error") {
      clearChildren(el.noteContent);
      el.noteStale.textContent =
        state.noteMessage || "Revision is stale. Select Refresh to retry.";
      el.noteStale.hidden = false;
    }
  }

  // ---- Inert Markdown renderer (strictly DOM text nodes, zero innerHTML) ----

  function appendInertInline(parent, text) {
    // Parse inline code, images (inert), links (inert), wikilinks (inert), bold, italic.
    // Raw HTML tags and dangerous URLs remain inert plain text.
    const tokenRe =
      /(`[^`\n]+`)|(!\[[^\]]*\]\([^)]*\))|(\[[^\]]+\]\([^)]*\))|(\[\[[^\]]+\]\])|(\*\*[^*\n]+\*\*)|(\*[^*\n]+\*)/g;
    let lastIndex = 0;
    let match;
    while ((match = tokenRe.exec(text)) !== null) {
      if (match.index > lastIndex) {
        parent.appendChild(document.createTextNode(text.slice(lastIndex, match.index)));
      }
      const full = match[0];
      if (match[1]) {
        const code = document.createElement("code");
        code.textContent = full.slice(1, -1);
        parent.appendChild(code);
      } else if (match[2]) {
        // Render image syntax as inert text; never emit <img> or fetch remote URLs.
        const altMatch = /^!\[([^\]]*)\]/.exec(full);
        const span = document.createElement("span");
        span.className = "md-media-inert";
        span.textContent = `[image: ${altMatch && altMatch[1] ? altMatch[1] : "omitted"}]`;
        parent.appendChild(span);
      } else if (match[3]) {
        // Render link syntax as inert text; never emit clickable <a href>.
        const linkMatch = /^\[([^\]]+)\]\(([^)]*)\)$/.exec(full);
        const span = document.createElement("span");
        span.className = "md-link-inert";
        span.textContent = linkMatch ? linkMatch[1] : full;
        parent.appendChild(span);
      } else if (match[4]) {
        const span = document.createElement("span");
        span.className = "md-link-inert";
        span.textContent = full;
        parent.appendChild(span);
      } else if (match[5]) {
        const strong = document.createElement("strong");
        strong.textContent = full.slice(2, -2);
        parent.appendChild(strong);
      } else if (match[6]) {
        const em = document.createElement("em");
        em.textContent = full.slice(1, -1);
        parent.appendChild(em);
      }
      lastIndex = tokenRe.lastIndex;
    }
    if (lastIndex < text.length) {
      parent.appendChild(document.createTextNode(text.slice(lastIndex)));
    }
  }

  function renderInertMarkdown(container, markdown) {
    clearChildren(container);
    const normalized = String(markdown || "").replace(/\r\n?/g, "\n");
    if (!normalized.trim()) {
      const empty = document.createElement("p");
      empty.className = "md-empty-note";
      empty.textContent = "(Empty note)";
      container.appendChild(empty);
      return;
    }

    const lines = normalized.split("\n");
    let i = 0;

    // Optional YAML frontmatter block rendered inertly.
    if (lines[0] === "---") {
      let endIdx = -1;
      for (let j = 1; j < lines.length; j += 1) {
        if (lines[j] === "---") {
          endIdx = j;
          break;
        }
      }
      if (endIdx !== -1) {
        const pre = document.createElement("pre");
        pre.className = "md-frontmatter";
        pre.textContent = lines.slice(0, endIdx + 1).join("\n");
        container.appendChild(pre);
        i = endIdx + 1;
      }
    }

    while (i < lines.length) {
      const line = lines[i];

      if (!line.trim()) {
        i += 1;
        continue;
      }

      // Fenced code block.
      const fenceMatch = /^(`{3,}|~{3,})/.exec(line);
      if (fenceMatch) {
        const fenceChar = fenceMatch[1][0];
        const fenceLen = fenceMatch[1].length;
        const codeLines = [];
        i += 1;
        while (i < lines.length) {
          const closeMatch = new RegExp(`^${fenceChar}{${fenceLen},}\\s*$`);
          if (closeMatch.test(lines[i])) {
            i += 1;
            break;
          }
          codeLines.push(lines[i]);
          i += 1;
        }
        const pre = document.createElement("pre");
        const code = document.createElement("code");
        code.textContent = codeLines.join("\n");
        pre.appendChild(code);
        container.appendChild(pre);
        continue;
      }

      // ATX headings.
      const headingMatch = /^(#{1,6})\s+(.*)$/.exec(line);
      if (headingMatch) {
        const level = headingMatch[1].length;
        const h = document.createElement(`h${level}`);
        appendInertInline(h, headingMatch[2]);
        container.appendChild(h);
        i += 1;
        continue;
      }

      // Horizontal rule.
      if (/^(\*\s*\*\s*\*+|-\s*-\s*-+|_\s*_\s*_+)\s*$/.test(line)) {
        container.appendChild(document.createElement("hr"));
        i += 1;
        continue;
      }

      // Blockquote.
      if (/^>\s?/.test(line)) {
        const quoteLines = [];
        while (i < lines.length && /^>\s?/.test(lines[i])) {
          quoteLines.push(lines[i].replace(/^>\s?/, ""));
          i += 1;
        }
        const bq = document.createElement("blockquote");
        const p = document.createElement("p");
        appendInertInline(p, quoteLines.join("\n"));
        bq.appendChild(p);
        container.appendChild(bq);
        continue;
      }

      // Unordered list (task syntax rendered as inert text — never interactive checkboxes).
      if (/^\s*[-*+]\s+/.test(line)) {
        const ul = document.createElement("ul");
        while (i < lines.length && /^\s*[-*+]\s+/.test(lines[i])) {
          const li = document.createElement("li");
          const content = lines[i].replace(/^\s*[-*+]\s+/, "");
          const checkMatch = /^\[([ xX])\]\s+(.*)$/.exec(content);
          if (checkMatch) {
            const box = document.createElement("span");
            box.className = "md-check-inert";
            box.textContent = `[${checkMatch[1]}]`;
            li.appendChild(box);
            appendInertInline(li, checkMatch[2]);
          } else {
            appendInertInline(li, content);
          }
          ul.appendChild(li);
          i += 1;
        }
        container.appendChild(ul);
        continue;
      }

      // Ordered list.
      if (/^\s*\d+\.\s+/.test(line)) {
        const ol = document.createElement("ol");
        while (i < lines.length && /^\s*\d+\.\s+/.test(lines[i])) {
          const li = document.createElement("li");
          appendInertInline(li, lines[i].replace(/^\s*\d+\.\s+/, ""));
          ol.appendChild(li);
          i += 1;
        }
        container.appendChild(ol);
        continue;
      }

      // Paragraph.
      const paraLines = [];
      while (
        i < lines.length &&
        lines[i].trim() &&
        !/^(#{1,6})\s+/.test(lines[i]) &&
        !/^(`{3,}|~{3,})/.test(lines[i]) &&
        !/^>\s?/.test(lines[i]) &&
        !/^\s*[-*+]\s+/.test(lines[i]) &&
        !/^\s*\d+\.\s+/.test(lines[i]) &&
        !/^(\*\s*\*\s*\*+|-\s*-\s*-+|_\s*_\s*_+)\s*$/.test(lines[i])
      ) {
        paraLines.push(lines[i]);
        i += 1;
      }
      const p = document.createElement("p");
      appendInertInline(p, paraLines.join(" "));
      container.appendChild(p);
    }
  }

  // ---- Access denial & fail-closed view clearing ----

  function closeEventStream() {
    if (state.reconnectTimer !== null) {
      clearTimeout(state.reconnectTimer);
      state.reconnectTimer = null;
    }
    if (state.eventSource) {
      state.eventSource.close();
      state.eventSource = null;
    }
    setStreamState("closed");
  }

  function enterDeniedState(httpStatus, message) {
    closeEventStream();
    if (state.searchAbort) {
      state.searchAbort.abort();
      state.searchAbort = null;
    }
    if (state.readAbort) {
      state.readAbort.abort();
      state.readAbort = null;
    }
    state.searchSeq += 1;
    state.readSeq += 1;

    state.access = httpStatus === 401 ? "unauthenticated" : "forbidden";
    state.capabilities = null;
    state.generation = null;
    state.revision = "";
    state.stale = false;
    state.reason = "";
    state.transientStaleMessage = "";
    state.activeQuery = "";
    state.results = [];
    state.path = "";
    state.selectedHandle = "";
    state.selectedStableHandle = "";
    state.noteState = "forbidden";
    state.noteGeneration = null;
    state.noteMessage = "";

    el.searchInput.value = "";
    clearChildren(el.searchResults);
    clearChildren(el.noteContent);
    el.selectedHandle.textContent = "";

    el.noteGeneration.textContent = "";

    el.accessDenied.textContent =
      message ||
      (httpStatus === 401
        ? "Authentication required. Provide a valid rzm_session cookie."
        : "Access forbidden. View cleared.");
    el.accessDenied.hidden = false;
    if (httpStatus === 403) {
      state.reconnectTimer = setTimeout(() => {
        state.reconnectTimer = null;
        if (state.access === "forbidden") void fullRefresh();
      }, 30000);
    }

    updateStatusChrome();
    renderResultsList();
    renderNoteState();
  }

  // ---- API helpers ----

  async function apiRequest(method, path, body, signal) {
    const init = {
      method,
      credentials: "same-origin",
      cache: "no-store",
      signal,
      headers: {},
    };
    if (body !== undefined) {
      init.headers["Content-Type"] = "application/json";
      init.body = JSON.stringify(body);
    }
    const resp = await fetch(path, init);
    let data = {};
    try {
      data = await resp.json();
    } catch (_err) {
      data = {};
    }
    return { status: resp.status, ok: resp.ok, data };
  }

  async function fetchCapabilities() {
    const res = await apiRequest("GET", "/capabilities");
    if (res.status === 401 || res.status === 403) {
      enterDeniedState(res.status, res.data && res.data.message);
      return false;
    }
    if (res.status === 409) {
      state.transientStaleMessage =
        (res.data && res.data.message) || "Revision is stale; refresh to retry.";
      updateStatusChrome();
      return false;
    }
    if (!res.ok || res.data.mode !== "read-only" || res.data.readOnly !== true) {
      enterDeniedState(403, "Hosted read-only policy verification failed.");
      return false;
    }
    state.capabilities = res.data;
    el.readonlyBadge.textContent = "Read-only";
    return true;
  }

  async function fetchStatus() {
    const res = await apiRequest("GET", "/status");
    if (res.status === 401 || res.status === 403) {
      enterDeniedState(res.status, res.data && res.data.message);
      return null;
    }
    if (res.status === 409) {
      state.transientStaleMessage =
        (res.data && res.data.message) || "Revision is stale; refresh to retry.";
      updateStatusChrome();
      return null;
    }
    if (!res.ok) {
      state.transientStaleMessage =
        (res.data && res.data.message) || "Unable to read published status.";
      updateStatusChrome();
      return null;
    }
    return applyStatusUpdate(res.data);
  }

  function applyStatusUpdate(next) {
    if (
      typeof next.generation !== "number" ||
      typeof next.revision !== "string" ||
      typeof next.stale !== "boolean" ||
      typeof next.reason !== "string"
    ) {
      return null;
    }
    if (state.generation !== null && next.generation < state.generation) return null;
    const prevGen = state.generation;
    const prevRev = state.revision;
    const prevStale = state.stale;
    const prevReason = state.reason;

    state.access = "authorized";
    state.generation = next.generation;
    state.revision = next.revision;
    state.stale = next.stale;
    state.reason = next.reason;
    state.transientStaleMessage = "";
    el.accessDenied.hidden = true;
    el.accessDenied.textContent = "";

    updateStatusChrome();
    renderResultsList();

    const changed =
      prevGen !== null &&
      (prevGen !== next.generation ||
        prevRev !== next.revision ||
        prevStale !== next.stale ||
        prevReason !== next.reason);
    const generationChanged = prevGen !== null && prevGen !== next.generation;
    return { changed, generationChanged, status: next };
  }

  async function runSearch(query, generation, retryCount) {
    const trimmed = query.trim();
    if (!trimmed || state.access !== "authorized" || generation === null) return;

    if (state.searchAbort) state.searchAbort.abort();
    const controller = new AbortController();
    state.searchAbort = controller;
    const seq = (state.searchSeq += 1);
    state.activeQuery = trimmed;

    let res;
    try {
      res = await apiRequest(
        "POST",
        "/search",
        { generation, query: trimmed },
        controller.signal
      );
    } catch (err) {
      if (err && err.name === "AbortError") return;
      state.transientStaleMessage = "Search request failed; refresh to retry.";
      updateStatusChrome();
      return;
    }

    if (seq !== state.searchSeq || state.access !== "authorized") return;

    if (res.status === 401 || res.status === 403) {
      enterDeniedState(res.status, res.data && res.data.message);
      return;
    }

    if (res.status === 409) {
      if (retryCount < MAX_STALE_RETRIES) {
        const previous = state.generation;
        const refreshed = await fetchStatus();
        if (refreshed && state.generation !== previous) {
          await reconcileViewsForCurrentGeneration();
          return;
        }
        if (refreshed && state.access === "authorized" && state.generation !== null) {
          await runSearch(trimmed, state.generation, retryCount + 1);
          return;
        }
      }
      state.transientStaleMessage =
        (res.data && res.data.message) || "Search revision is stale; refresh to retry.";
      updateStatusChrome();
      return;
    }

    if (!res.ok) {
      state.transientStaleMessage =
        (res.data && res.data.message) || "Search failed.";
      updateStatusChrome();
      return;
    }

    const items = Array.isArray(res.data.results)
      ? res.data.results
      : (Array.isArray(res.data.handles) ? res.data.handles : []).map((h) => ({
          handle: h,
          stableHandle: stableHandleFor(h),
        }));

    state.results = items;
    if (state.selectedStableHandle) {
      const match = items.find((item) => item.stableHandle === state.selectedStableHandle);
      if (match) {
        state.selectedHandle = match.handle;
      }
    }
    state.transientStaleMessage = "";
    updateStatusChrome();
    renderResultsList();
    if (state.noteState === "loaded" && state.selectedHandle) {

      el.noteViewer.dataset.handle = state.selectedHandle;
    }
  }

  async function openNote(handle, generation, retryCount) {
    if (!handle || state.access !== "authorized" || generation === null) return;

    const stable = stableHandleFor(handle);
    if (!stable) return;

    if (state.readAbort) state.readAbort.abort();
    const controller = new AbortController();
    state.readAbort = controller;
    const seq = (state.readSeq += 1);

    state.selectedHandle = handle;
    state.selectedStableHandle = stable;
    state.path = "";
    state.noteState = "loading";
    state.noteMessage = "";
    renderResultsList();
    renderNoteState();

    let res;
    try {
      res = await apiRequest(
        "POST",
        "/read",
        { generation, handle },
        controller.signal
      );
    } catch (err) {
      if (err && err.name === "AbortError") return;
      state.noteState = "error";
      state.noteMessage = "Failed to load note. Refresh to retry.";
      renderNoteState();
      return;
    }

    if (seq !== state.readSeq || state.access !== "authorized") return;

    if (res.status === 401 || res.status === 403) {
      enterDeniedState(res.status, res.data && res.data.message);
      return;
    }

    if (res.status === 404) {
      state.noteState = "removed";
      state.noteGeneration = generation;
      state.noteMessage = `This note was removed in generation ${generation}.`;
      renderNoteState();
      return;
    }

    if (res.status === 409) {
      if (retryCount < MAX_STALE_RETRIES) {
        const previous = state.generation;
        const refreshed = await fetchStatus();
        if (refreshed && state.generation !== previous) {
          await reconcileViewsForCurrentGeneration();
          return;
        }
        if (refreshed && state.access === "authorized" && state.generation !== null) {
          // After a generation advance, always re-resolve through s_<32hex-stable>.
          await openNote(stable, state.generation, retryCount + 1);
          return;
        }
      }
      state.noteState = "stale";
      state.noteGeneration = generation;
      state.noteMessage =
        (res.data && res.data.message) || "Revision is stale. Select Refresh to retry.";
      state.transientStaleMessage = state.noteMessage;
      updateStatusChrome();
      renderNoteState();
      return;
    }

    if (!res.ok) {
      state.noteState = "error";
      state.noteMessage = (res.data && res.data.message) || "Could not open note.";
      renderNoteState();
      return;
    }

    state.noteGeneration =
      typeof res.data.generation === "number" ? res.data.generation : generation;
    state.path = res.data.path || "";
    state.noteState = "loaded";
    state.noteMessage = "";
    state.transientStaleMessage = "";
    renderInertMarkdown(el.noteContent, res.data.content || "");
    updateStatusChrome();
    renderNoteState();
  }

  async function reconcileViewsForCurrentGeneration() {
    if (state.access !== "authorized" || state.generation === null) return;
    const gen = state.generation;
    const jobs = [];
    if (state.activeQuery) {
      jobs.push(runSearch(state.activeQuery, gen, 0));
    }
    if (state.selectedStableHandle) {
      // Preserve selected note across edits and unambiguous renames via s_<32hex-stable>.
      jobs.push(openNote(state.selectedStableHandle, gen, 0));
    }
    await Promise.all(jobs);
  }

  async function fullRefresh() {
    if (!state.capabilities || state.access === "forbidden" || state.access === "unauthenticated") {
      const capsOk = await fetchCapabilities();
      if (!capsOk) return;
    }
    const updated = await fetchStatus();
    if (!updated || state.access !== "authorized") return;
    await reconcileViewsForCurrentGeneration();
    if (!state.eventSource) {
      connectEvents();
    }
  }

  // ---- SSE subscription with vaultInvalidationMachine reconnect semantics ----

  function handleStreamPayload(rawData, isRevisionEvent) {
    if (state.access !== "authorized") return;
    let parsed;
    try {
      parsed = JSON.parse(rawData);
    } catch (_err) {
      return;
    }
    const wasStale = state.stale || state.noteState === "stale";
    const applied = applyStatusUpdate(parsed);
    if (!applied) return;
    const recoveredFromStale = wasStale && !applied.status.stale;
    if (applied.generationChanged || (isRevisionEvent && recoveredFromStale)) {
      void reconcileViewsForCurrentGeneration();
    }
  }

  function scheduleReconnect() {
    if (state.access !== "authorized" || state.reconnectTimer !== null) return;
    state.reconnectTimer = setTimeout(() => {
      state.reconnectTimer = null;
      if (state.access === "authorized") {
        connectEvents();
      }
    }, RECONNECT_DELAY_MS);
  }

  function connectEvents() {
    if (state.access !== "authorized") return;
    if (state.eventSource) {
      state.eventSource.close();
      state.eventSource = null;
    }

    const wasDown = state.stream === "reconnecting" || state.stream === "closed";
    if (!wasDown) {
      setStreamState("connecting");
    }

    const es = new EventSource("/events", { withCredentials: true });
    state.eventSource = es;

    es.addEventListener("open", () => {
      if (state.eventSource !== es || state.access !== "authorized") return;
      const recovering = state.stream === "reconnecting";
      setStreamState("open");
      if (recovering) {
        // Following VaultInvalidationBridge semantics: reconnect after failure triggers full refetch.
        void fullRefresh();
      }
    });

    es.addEventListener("status", (evt) => {
      if (state.eventSource !== es) return;
      handleStreamPayload(evt.data, false);
    });

    es.addEventListener("revision", (evt) => {
      if (state.eventSource !== es) return;
      handleStreamPayload(evt.data, true);
    });

    es.addEventListener("error", () => {
      if (state.eventSource !== es) return;
      if (state.access !== "authorized") {
        closeEventStream();
        return;
      }
      setStreamState("reconnecting");
      // Probe /status immediately so revocation (401/403) clears the view instead of retrying.
      void (async () => {
        try {
          const res = await apiRequest("GET", "/status");
          if (state.eventSource !== es) return;
          if (res.status === 401 || res.status === 403) {
            enterDeniedState(res.status, res.data && res.data.message);
            return;
          }
          if (res.ok) {
            const applied = applyStatusUpdate(res.data);
            if (applied && applied.generationChanged) {
              void reconcileViewsForCurrentGeneration();
            }
          }
        } catch (_err) {
          // Transient network error; allow reconnect below.
        }
        if (state.eventSource === es && es.readyState === EventSource.CLOSED && state.access === "authorized") {
          es.close();
          state.eventSource = null;
          scheduleReconnect();
        }
      })();
    });
  }

  // ---- Event wiring ----

  el.searchForm.addEventListener("submit", (evt) => {
    evt.preventDefault();
    if (state.access !== "authorized" || state.generation === null) return;
    const query = el.searchInput.value.trim();
    if (!query) {
      el.searchSummary.textContent = "Enter a search query.";
      return;
    }
    void runSearch(query, state.generation, 0);
  });

  el.refreshButton.addEventListener("click", () => {
    void fullRefresh();
  });

  // ---- Bootstrap ----

  async function bootstrap() {
    updateStatusChrome();
    renderNoteState();

    const capsOk = await fetchCapabilities();
    if (!capsOk) return;

    const statusResult = await fetchStatus();
    if (!statusResult || state.access !== "authorized") return;

    renderNoteState();
    connectEvents();
  }

  void bootstrap();
})();
