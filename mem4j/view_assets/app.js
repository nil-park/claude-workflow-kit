(function () {
  "use strict";

  const PAGE_SIZE = 20;
  let visibleTurns = PAGE_SIZE;
  let latestState = null;

  const expandedInjects = new Set();
  const injectBodyCache = new Map();
  const injectErrorMap = new Map();
  const injectLoadingSet = new Set();

  const newerNoticeEl = document.getElementById("newer-notice");
  const sessionMetaEl = document.getElementById("session-meta");
  const liveStatusEl = document.getElementById("live-status");
  const liveLabelEl = document.getElementById("live-label");
  const summaryBodyEl = document.getElementById("summary-body");
  const ratioValueEl = document.getElementById("ratio-value");
  const timelineEl = document.getElementById("timeline");
  const loadMoreWrapEl = document.getElementById("load-more-wrap");
  const loadMoreBtnEl = document.getElementById("load-more-btn");

  loadMoreBtnEl.addEventListener("click", function () {
    visibleTurns += PAGE_SIZE;
    if (latestState) {
      renderTimeline(latestState.turns || []);
    }
  });

  function formatNumber(n) {
    if (!n) return "0";
    if (n >= 1_000_000) return (n / 1_000_000).toFixed(1) + "M";
    if (n >= 1_000) return (n / 1_000).toFixed(1) + "k";
    return String(n);
  }

  function formatCost(v) {
    if (v === null || v === undefined) return "";
    return "$" + Number(v).toFixed(4);
  }

  function formatMs(ms) {
    if (ms === null || ms === undefined) return "-";
    if (ms < 1000) return ms + "ms";
    const secs = ms / 1000;
    if (secs < 60) return secs.toFixed(1) + "s";
    const mins = Math.floor(secs / 60);
    const rem = Math.floor(secs % 60);
    return mins + "m " + rem + "s";
  }

  function formatLocalTime(iso) {
    if (!iso) return "-";
    const d = new Date(iso);
    if (Number.isNaN(d.getTime())) return iso;
    return d.toLocaleTimeString([], {
      hour: "numeric",
      minute: "2-digit",
      second: "2-digit",
    });
  }

  function createEl(tag, className, text) {
    const el = document.createElement(tag);
    if (className) el.className = className;
    if (text !== undefined && text !== null) el.textContent = text;
    return el;
  }

  function renderMeta(state) {
    sessionMetaEl.replaceChildren();
    const pairs = [
      ["Session:", state.sessionId || "-"],
      ["CWD:", state.cwd || "-"],
      ["Model:", state.model || "-"],
      ["Started:", formatLocalTime(state.startedAt)],
      ["Last:", formatLocalTime(state.lastAt)],
    ];
    for (const [label, val] of pairs) {
      const wrap = createEl("span", "meta-item");
      wrap.appendChild(createEl("span", "meta-label", label));
      wrap.appendChild(createEl("span", "meta-val", val));
      sessionMetaEl.appendChild(wrap);
    }

    if (state.newerSessionId) {
      newerNoticeEl.textContent =
        "Newer session detected in this project folder (" +
        state.newerSessionId +
        "). Keeping the current session; restart mem4j view to switch.";
      newerNoticeEl.classList.remove("hidden");
    } else {
      newerNoticeEl.classList.add("hidden");
    }
  }

  function renderSummary(summary) {
    summaryBodyEl.replaceChildren();
    const rows = (summary && summary.rows) || [];
    for (const row of rows) {
      const tr = createEl("tr", row.category === "total" ? "total-row" : "");
      const t = row.tokens || {};
      const cells = [
        [row.label, "col-left"],
        [formatNumber(t.input), ""],
        [formatNumber(t.cacheWrite5m), ""],
        [formatNumber(t.cacheWrite1h), ""],
        [formatNumber(t.cacheRead), ""],
        [formatNumber(t.output), ""],
        [formatCost(row.costUsd), ""],
        [formatMs(row.latencyP50Ms), ""],
        [formatMs(row.latencyP90Ms), ""],
      ];
      for (const [text, cls] of cells) {
        tr.appendChild(createEl("td", cls, text));
      }
      summaryBodyEl.appendChild(tr);
    }

    ratioValueEl.classList.remove("warn", "high");
    const ratio = summary ? summary.backgroundMainRatio : null;
    if (ratio === null || ratio === undefined) {
      ratioValueEl.textContent = "-";
    } else {
      ratioValueEl.textContent = Number(ratio).toFixed(1) + " %";
      if (ratio >= 100) {
        ratioValueEl.classList.add("high");
      } else if (ratio >= 30) {
        ratioValueEl.classList.add("warn");
      }
    }
  }

  function formatItemMessage(item) {
    if (item.event === "claude-post-tool-use") {
      if (item.count > 1) {
        return item.message + " \u00d7" + item.count + " (mean " + formatMs(item.durationMs) + ")";
      }
      return item.message + " (" + formatMs(item.durationMs) + ")";
    }
    return item.message || "";
  }

  function fetchInjectBody(id) {
    if (injectBodyCache.has(id) || injectLoadingSet.has(id)) {
      return;
    }
    injectLoadingSet.add(id);
    injectErrorMap.delete(id);
    fetch("/api/inject/" + encodeURIComponent(id))
      .then(function (resp) {
        if (!resp.ok) {
          throw new Error("HTTP " + resp.status);
        }
        return resp.text();
      })
      .then(function (text) {
        injectBodyCache.set(id, text);
        injectErrorMap.delete(id);
      })
      .catch(function (err) {
        const detail = err && err.message ? err.message : "network error";
        injectErrorMap.set(id, "Failed to load body (" + detail + ")");
      })
      .finally(function () {
        injectLoadingSet.delete(id);
        if (latestState) {
          renderTimeline(latestState.turns || []);
        }
      });
  }

  function formatInjectToggleLabel(item, expanded) {
    if (expanded) {
      return "Hide";
    }
    if (item.injectLen > 0) {
      return "Show (" + formatNumber(item.injectLen) + " chars)";
    }
    return "Show";
  }

  function renderTimeline(turns) {
    timelineEl.replaceChildren();
    if (!turns || turns.length === 0) {
      timelineEl.appendChild(createEl("div", "card empty-state", "No events recorded yet."));
      loadMoreWrapEl.classList.add("hidden");
      return;
    }

    const slice = turns.slice(0, visibleTurns);
    for (const group of slice) {
      const card = createEl("article", "turn-card");
      const header = createEl("header", "turn-header");
      const title = group.turn > 0 ? "Prompt #" + group.turn : "Session";
      header.appendChild(createEl("span", "turn-title", title));
      header.appendChild(createEl("span", "turn-time", formatLocalTime(group.timestamp)));
      if (group.text) {
        header.appendChild(createEl("span", "turn-prompt", '"' + group.text + '"'));
      }
      card.appendChild(header);

      const list = createEl("div", "turn-items");
      const items = group.items || [];
      for (const item of items) {
        const row = createEl("div", "item-row");
        row.appendChild(createEl("span", "item-time", formatLocalTime(item.timestamp)));
        const badge = item.badge || "hook";
        row.appendChild(createEl("span", "badge badge-" + badge, badge));
        const modeCls = item.mode === "async" ? "item-mode async" : "item-mode";
        row.appendChild(createEl("span", modeCls, item.mode || "sync"));

        const msgEl = createEl("span", "item-msg", formatItemMessage(item));
        if (item.injectId) {
          const injectId = item.injectId;
          const expanded = expandedInjects.has(injectId);
          const btn = createEl(
            "button",
            "inject-toggle",
            formatInjectToggleLabel(item, expanded),
          );
          btn.type = "button";
          btn.setAttribute("aria-expanded", expanded ? "true" : "false");
          btn.addEventListener("click", function () {
            if (expandedInjects.has(injectId)) {
              expandedInjects.delete(injectId);
            } else {
              expandedInjects.add(injectId);
              if (!injectBodyCache.has(injectId)) {
                fetchInjectBody(injectId);
              }
            }
            if (latestState) {
              renderTimeline(latestState.turns || []);
            }
          });
          msgEl.appendChild(btn);
        }
        row.appendChild(msgEl);
        row.appendChild(createEl("span", "item-cost cost-" + badge, formatCost(item.costUsd)));
        list.appendChild(row);

        if (item.injectId && expandedInjects.has(item.injectId)) {
          const bodyWrap = createEl("div", "inject-body-wrap");
          if (injectBodyCache.has(item.injectId)) {
            bodyWrap.appendChild(createEl("pre", "inject-body", injectBodyCache.get(item.injectId)));
          } else if (injectErrorMap.has(item.injectId)) {
            bodyWrap.appendChild(createEl("div", "inject-error", injectErrorMap.get(item.injectId)));
          } else {
            bodyWrap.appendChild(createEl("div", "inject-loading", "Loading..."));
          }
          list.appendChild(bodyWrap);
        }
      }
      card.appendChild(list);
      timelineEl.appendChild(card);
    }

    const remaining = turns.length - slice.length;
    if (remaining > 0) {
      loadMoreBtnEl.textContent = "Load older prompts (" + remaining + " remaining)";
      loadMoreWrapEl.classList.remove("hidden");
    } else {
      loadMoreWrapEl.classList.add("hidden");
    }
  }

  function render(state) {
    latestState = state;
    if (state.sessionId) {
      document.title = "mem4j view - " + state.sessionId;
    }
    renderMeta(state);
    renderSummary(state.summary);
    renderTimeline(state.turns || []);
  }

  function connectSSE() {
    const es = new EventSource("/events");
    es.onopen = function () {
      liveStatusEl.classList.remove("error");
      liveStatusEl.classList.add("connected");
      liveLabelEl.textContent = "Live";
    };
    es.addEventListener("state", function (ev) {
      try {
        const data = JSON.parse(ev.data);
        render(data);
      } catch (_err) {
        // Ignore malformed payloads.
      }
    });
    es.onerror = function () {
      liveStatusEl.classList.remove("connected");
      liveStatusEl.classList.add("error");
      liveLabelEl.textContent = "Reconnecting";
    };
  }

  connectSSE();
})();
