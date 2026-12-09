(() => {
  "use strict";

  const DEFAULT_BIN = "/data/adb/modules/nearspot/bin/arm64/nearspotd";
  const EXEC_TIMEOUT_MS = 15000;
  const FOLLOW_UP_REFRESH_MS = 500;
  const TOAST_DURATION_MS = 2600;
  const TOAST_ERROR_DURATION_MS = 4200;
  const MAC_PATTERN = /^[0-9A-F]{2}(:[0-9A-F]{2}){5}$/i;
  const SVG_NS = "http://www.w3.org/2000/svg";

  const PHASE_META = {
    scanning: { tone: "active", label: "正在扫描" },
    cooldown: { tone: "info", label: "冷却等待中" },
    init: { tone: "info", label: "初始化中" },
    paused_wifi: { tone: "neutral", label: "已暂停 · Wi-Fi 已连接" },
    paused_hotspot: { tone: "neutral", label: "已暂停 · 热点已开启" },
    paused_disabled: { tone: "neutral", label: "已暂停 · 自动热点已关闭" },
    paused_no_target: { tone: "warn", label: "已暂停 · 未选择手机" },
    paused_bluetooth_off: { tone: "warn", label: "已暂停 · 蓝牙已关闭" },
  };

  const KEY_STATUS_META = {
    irk: { label: "IRK 可用", className: "badge-good" },
    encrypted: { label: "密钥已加密 · 仅 MAC", className: "badge-warn" },
    unavailable: { label: "无 IRK · 仅 MAC", className: "badge-neutral" },
  };

  const dom = {
    versionPill: document.getElementById("version-pill"),
    refreshBtn: document.getElementById("refresh-btn"),
    bridgeBanner: document.getElementById("bridge-banner"),
    statusDot: document.getElementById("status-dot"),
    statusPhase: document.getElementById("status-phase"),
    chipWifi: document.getElementById("chip-wifi"),
    chipWifiValue: document.getElementById("chip-wifi-value"),
    chipHotspot: document.getElementById("chip-hotspot"),
    chipHotspotValue: document.getElementById("chip-hotspot-value"),
    chipBt: document.getElementById("chip-bt"),
    chipBtValue: document.getElementById("chip-bt-value"),
    statusMeta: document.getElementById("status-meta"),
    statusError: document.getElementById("status-error"),
    statusErrorLines: document.getElementById("status-error-lines"),
    loadRetryWrap: document.getElementById("load-retry-wrap"),
    retryBtn: document.getElementById("retry-btn"),
    switchAutoHotspot: document.getElementById("switch-auto-hotspot"),
    switchStopWifi: document.getElementById("switch-stop-wifi"),
    noTargetHint: document.getElementById("no-target-hint"),
    bondedCount: document.getElementById("bonded-count"),
    clearDeviceBtn: document.getElementById("clear-device-btn"),
    customTargetNotice: document.getElementById("custom-target-notice"),
    customTargetCounts: document.getElementById("custom-target-counts"),
    missingSelectedNotice: document.getElementById("missing-selected-notice"),
    missingSelectedText: document.getElementById("missing-selected-text"),
    btErrorCard: document.getElementById("bt-error-card"),
    btErrorText: document.getElementById("bt-error-text"),
    deviceSkeleton: document.getElementById("device-skeleton"),
    deviceRadiogroup: document.getElementById("device-radiogroup"),
    bondedList: document.getElementById("bonded-list"),
    bondedEmpty: document.getElementById("bonded-empty"),
    bondedEmptyText: document.getElementById("bonded-empty-text"),
    unbondedSection: document.getElementById("unbonded-section"),
    unbondedToggle: document.getElementById("unbonded-toggle"),
    unbondedToggleLabel: document.getElementById("unbonded-toggle-label"),
    unbondedList: document.getElementById("unbonded-list"),
    toast: document.getElementById("toast"),
  };

  let callbackSeq = 0;
  let fieldSeq = 0;
  let mutationEpoch = 0;
  let inFlightMutations = 0;
  let needsFollowUpRefresh = false;
  let mutationQueue = Promise.resolve();
  let isRefreshing = false;
  let followUpTimer = null;
  let toastTimer = null;
  let toastHideTimer = null;

  let hasBridge = false;
  let binPath = DEFAULT_BIN;
  let serverState = null;
  let loadError = "";
  let unbondedExpanded = false;
  let unbondedTouched = false;

  const pending = {
    autoHotspot: { value: null, seq: 0 },
    stopHotspotOnWifi: { value: null, seq: 0 },
    device: { op: null, seq: 0 },
  };

  function shellQuote(str) {
    return `'${String(str).replace(/'/g, "'\\''")}'`;
  }

  function normalizeMac(value) {
    return typeof value === "string" ? value.trim().toUpperCase() : "";
  }

  function asString(value) {
    return typeof value === "string" ? value : "";
  }

  function asNumber(value) {
    return typeof value === "number" && Number.isFinite(value) ? value : 0;
  }

  function resolveBinaryPath() {
    if (typeof window.ksu?.moduleInfo !== "function") {
      return DEFAULT_BIN;
    }
    try {
      const raw = window.ksu.moduleInfo();
      const info = typeof raw === "string" ? JSON.parse(raw) : raw;
      const dir = typeof info?.moduleDir === "string" ? info.moduleDir.trim() : "";
      if (dir.startsWith("/") && !dir.includes("\0")) {
        const trimmed = dir.replace(/\/+$/, "");
        if (trimmed) {
          return `${trimmed}/bin/arm64/nearspotd`;
        }
      }
    } catch {
      return DEFAULT_BIN;
    }
    return DEFAULT_BIN;
  }

  function cleanupCallback(name) {
    try {
      delete window[name];
    } catch {
      window[name] = undefined;
    }
  }

  function ksuExec(cmd) {
    if (typeof window.ksu?.exec !== "function") {
      return Promise.reject(new Error("KernelSU WebUI 接口不可用"));
    }

    return new Promise((resolve, reject) => {
      callbackSeq += 1;
      const callbackName = `nearspot_cb_${callbackSeq}_${Date.now()}`;
      let settled = false;

      const timer = setTimeout(() => {
        if (settled) {
          return;
        }
        settled = true;
        cleanupCallback(callbackName);
        reject(new Error("命令执行超时（15 秒）"));
      }, EXEC_TIMEOUT_MS);

      window[callbackName] = (errno, stdout, stderr) => {
        if (settled) {
          return;
        }
        settled = true;
        clearTimeout(timer);
        cleanupCallback(callbackName);
        const code = Number(errno);
        const out = asString(stdout);
        const err = asString(stderr);
        if (Number.isFinite(code) && code === 0) {
          resolve(out);
          return;
        }
        const detail = err.trim() || out.trim() || `退出码 ${String(errno)}`;
        reject(new Error(detail));
      };

      try {
        window.ksu.exec(cmd, "{}", callbackName);
      } catch (err) {
        if (settled) {
          return;
        }
        settled = true;
        clearTimeout(timer);
        cleanupCallback(callbackName);
        const message = err instanceof Error ? err.message : String(err);
        reject(new Error(message || "调用 KernelSU 接口失败"));
      }
    });
  }

  function normalizeDevice(raw) {
    const keyStatus = asString(raw?.key_status);
    return {
      address: asString(raw?.address).trim(),
      name: asString(raw?.name).trim(),
      keyStatus: Object.prototype.hasOwnProperty.call(KEY_STATUS_META, keyStatus)
        ? keyStatus
        : "unavailable",
      bonded: Boolean(raw?.bonded),
      selected: Boolean(raw?.selected),
    };
  }

  function normalizeState(raw) {
    if (!raw || typeof raw !== "object" || Array.isArray(raw)) {
      throw new Error("返回的状态数据格式无效");
    }
    const cfg = raw.config && typeof raw.config === "object" ? raw.config : {};
    const rt = raw.runtime && typeof raw.runtime === "object" ? raw.runtime : {};
    const devices = Array.isArray(raw.devices) ? raw.devices.map(normalizeDevice) : [];
    return {
      version: asString(raw.version).trim(),
      configPath: asString(raw.config_path),
      btConfigPath: asString(raw.bt_config_path),
      btConfigError: asString(raw.bt_config_error).trim(),
      reloaded: Boolean(raw.reloaded),
      config: {
        autoHotspot: Boolean(cfg.auto_hotspot),
        stopHotspotOnWifi: Boolean(cfg.stop_hotspot_on_wifi),
        selectedAddress: asString(cfg.selected_address).trim(),
        customTarget: Boolean(cfg.custom_target),
        irkCount: asNumber(cfg.irk_count),
        identityMacCount: asNumber(cfg.identity_mac_count),
        configError: asString(cfg.config_error).trim(),
      },
      runtime: {
        running: Boolean(rt.running),
        phase: asString(rt.phase).trim(),
        wifiConnected: Boolean(rt.wifi_connected),
        hotspotActive: Boolean(rt.hotspot_active),
        bluetoothEnabled: Boolean(rt.bluetooth_enabled),
        inspected: Boolean(rt.inspected),
        lastSeenTarget: Boolean(rt.last_seen_target),
        lastSeenRssi: asNumber(rt.last_seen_rssi),
        lastHitCount: asNumber(rt.last_hit_count),
        lastTriggerAt: asString(rt.last_trigger_at).trim(),
        lastStopHotspotAt: asString(rt.last_stop_hotspot_at).trim(),
        lastError: asString(rt.last_error).trim(),
        updatedAt: asString(rt.updated_at).trim(),
      },
      devices,
    };
  }

  function parseStateOutput(stdout) {
    const text = stdout.trim();
    if (!text) {
      throw new Error("命令未返回状态数据");
    }
    let parsed;
    try {
      parsed = JSON.parse(text);
    } catch {
      throw new Error("返回的状态 JSON 解析失败");
    }
    return normalizeState(parsed);
  }

  async function execUiState() {
    const cmd = `${shellQuote(binPath)} ui-state`;
    const stdout = await ksuExec(cmd);
    return parseStateOutput(stdout);
  }

  async function execUiApply(args) {
    const cmd = `${shellQuote(binPath)} ui-apply ${args.join(" ")}`;
    const stdout = await ksuExec(cmd);
    return parseStateOutput(stdout);
  }

  function pad2(n) {
    return String(n).padStart(2, "0");
  }

  function formatTimestamp(iso) {
    const ms = Date.parse(iso);
    if (!Number.isFinite(ms)) {
      return iso;
    }
    const date = new Date(ms);
    const now = new Date();
    const sameYear = date.getFullYear() === now.getFullYear();
    const sameDay =
      sameYear &&
      date.getMonth() === now.getMonth() &&
      date.getDate() === now.getDate();

    const hh = pad2(date.getHours());
    const mm = pad2(date.getMinutes());
    const ss = pad2(date.getSeconds());
    if (sameDay) {
      return `${hh}:${mm}:${ss}`;
    }
    const mo = pad2(date.getMonth() + 1);
    const dd = pad2(date.getDate());
    if (sameYear) {
      return `${mo}-${dd} ${hh}:${mm}`;
    }
    return `${date.getFullYear()}-${mo}-${dd} ${hh}:${mm}`;
  }

  function createCheckSvg() {
    const svg = document.createElementNS(SVG_NS, "svg");
    svg.setAttribute("viewBox", "0 0 16 16");
    svg.setAttribute("width", "12");
    svg.setAttribute("height", "12");
    svg.setAttribute("fill", "none");
    svg.setAttribute("stroke", "currentColor");
    svg.setAttribute("stroke-width", "2.4");
    svg.setAttribute("stroke-linecap", "round");
    svg.setAttribute("stroke-linejoin", "round");
    svg.setAttribute("aria-hidden", "true");
    const polyline = document.createElementNS(SVG_NS, "polyline");
    polyline.setAttribute("points", "3.2 8.4 6.5 11.6 12.8 4.8");
    svg.appendChild(polyline);
    return svg;
  }

  function showToast(message, tone = "default") {
    clearTimeout(toastTimer);
    clearTimeout(toastHideTimer);
    dom.toast.textContent = message;
    dom.toast.dataset.tone = tone;
    dom.toast.hidden = false;
    void dom.toast.offsetWidth;
    dom.toast.classList.add("is-visible");

    const duration = tone === "error" ? TOAST_ERROR_DURATION_MS : TOAST_DURATION_MS;
    toastTimer = setTimeout(() => {
      dom.toast.classList.remove("is-visible");
      toastHideTimer = setTimeout(() => {
        dom.toast.hidden = true;
      }, 200);
    }, duration);
  }

  function hasConfiguredTarget(config) {
    return Boolean(
      config.selectedAddress ||
        config.customTarget ||
        config.irkCount > 0 ||
        config.identityMacCount > 0
    );
  }

  function effectiveAutoHotspot() {
    if (pending.autoHotspot.value !== null) {
      return pending.autoHotspot.value;
    }
    return serverState ? serverState.config.autoHotspot : false;
  }

  function effectiveStopWifi() {
    if (pending.stopHotspotOnWifi.value !== null) {
      return pending.stopHotspotOnWifi.value;
    }
    return serverState ? serverState.config.stopHotspotOnWifi : false;
  }

  function setChip(chipEl, valueEl, state, label) {
    chipEl.dataset.state = state;
    valueEl.textContent = label;
  }

  function resolvePhasePresentation(state) {
    const rt = state.runtime;
    if (!rt.running) {
      return { tone: "danger", label: "守护进程未运行" };
    }
    const base = Object.prototype.hasOwnProperty.call(PHASE_META, rt.phase)
      ? PHASE_META[rt.phase]
      : { tone: "info", label: "运行中" };
    if (rt.lastError || state.config.configError) {
      return { tone: "danger", label: base.label };
    }
    return base;
  }

  function renderStatus() {
    dom.refreshBtn.disabled = !hasBridge || isRefreshing || inFlightMutations > 0;
    dom.refreshBtn.classList.toggle("is-loading", isRefreshing);

    if (!hasBridge) {
      dom.versionPill.hidden = true;
      dom.statusDot.dataset.tone = "neutral";
      dom.statusPhase.textContent = "等待 KernelSU 环境";
      setChip(dom.chipWifi, dom.chipWifiValue, "unknown", "未检测");
      setChip(dom.chipHotspot, dom.chipHotspotValue, "unknown", "未检测");
      setChip(dom.chipBt, dom.chipBtValue, "unknown", "未检测");
      dom.statusMeta.hidden = true;
      dom.statusError.hidden = true;
      dom.loadRetryWrap.hidden = true;
      return;
    }

    if (!serverState) {
      dom.versionPill.hidden = true;
      setChip(dom.chipWifi, dom.chipWifiValue, "unknown", "未检测");
      setChip(dom.chipHotspot, dom.chipHotspotValue, "unknown", "未检测");
      setChip(dom.chipBt, dom.chipBtValue, "unknown", "未检测");
      dom.statusMeta.hidden = true;

      if (loadError) {
        dom.statusDot.dataset.tone = "danger";
        dom.statusPhase.textContent = "状态读取失败";
        dom.statusErrorLines.replaceChildren();
        const line = document.createElement("p");
        line.className = "inline-alert-line";
        line.textContent = loadError;
        dom.statusErrorLines.appendChild(line);
        dom.statusError.hidden = false;
        dom.loadRetryWrap.hidden = false;
        dom.retryBtn.disabled = isRefreshing;
      } else {
        dom.statusDot.dataset.tone = "neutral";
        dom.statusPhase.textContent = "正在读取状态…";
        dom.statusError.hidden = true;
        dom.loadRetryWrap.hidden = true;
      }
      return;
    }

    dom.loadRetryWrap.hidden = true;

    if (serverState.version) {
      dom.versionPill.textContent = serverState.version;
      dom.versionPill.hidden = false;
    } else {
      dom.versionPill.hidden = true;
    }

    const phase = resolvePhasePresentation(serverState);
    dom.statusDot.dataset.tone = phase.tone;
    dom.statusPhase.textContent = phase.label;

    const rt = serverState.runtime;
    if (rt.running && rt.inspected) {
      setChip(
        dom.chipWifi,
        dom.chipWifiValue,
        rt.wifiConnected ? "on" : "off",
        rt.wifiConnected ? "已连接" : "未连接"
      );
      setChip(
        dom.chipHotspot,
        dom.chipHotspotValue,
        rt.hotspotActive ? "on" : "off",
        rt.hotspotActive ? "已开启" : "已关闭"
      );
      const btState = rt.bluetoothEnabled
        ? "on"
        : rt.phase === "paused_bluetooth_off"
          ? "warn"
          : "off";
      setChip(
        dom.chipBt,
        dom.chipBtValue,
        btState,
        rt.bluetoothEnabled ? "已开启" : "已关闭"
      );
    } else {
      setChip(dom.chipWifi, dom.chipWifiValue, "unknown", "未检测");
      setChip(dom.chipHotspot, dom.chipHotspotValue, "unknown", "未检测");
      setChip(dom.chipBt, dom.chipBtValue, "unknown", "未检测");
    }

    const metaItems = [];
    if (rt.lastSeenTarget) {
      if (rt.lastSeenRssi !== 0) {
        metaItems.push(`最近发现目标 ${rt.lastSeenRssi} dBm`);
      } else {
        metaItems.push("最近已发现目标");
      }
    }
    if (rt.lastTriggerAt) {
      metaItems.push(`上次开热点 ${formatTimestamp(rt.lastTriggerAt)}`);
    }
    if (rt.lastStopHotspotAt) {
      metaItems.push(`上次关热点 ${formatTimestamp(rt.lastStopHotspotAt)}`);
    }

    dom.statusMeta.replaceChildren();
    if (metaItems.length > 0) {
      for (const text of metaItems) {
        const span = document.createElement("span");
        span.textContent = text;
        dom.statusMeta.appendChild(span);
      }
      dom.statusMeta.hidden = false;
    } else {
      dom.statusMeta.hidden = true;
    }

    const errors = [];
    if (serverState.config.configError) {
      errors.push(`配置错误：${serverState.config.configError}`);
    }
    if (rt.lastError) {
      errors.push(`运行错误：${rt.lastError}`);
    }
    dom.statusErrorLines.replaceChildren();
    if (errors.length > 0) {
      for (const errText of errors) {
        const line = document.createElement("p");
        line.className = "inline-alert-line";
        line.textContent = errText;
        dom.statusErrorLines.appendChild(line);
      }
      dom.statusError.hidden = false;
    } else {
      dom.statusError.hidden = true;
    }
  }

  function renderSwitches() {
    const enabled = hasBridge && serverState !== null;
    dom.switchAutoHotspot.disabled = !enabled;
    dom.switchStopWifi.disabled = !enabled;
    dom.switchAutoHotspot.closest(".switch-row")?.classList.toggle("is-disabled", !enabled);
    dom.switchStopWifi.closest(".switch-row")?.classList.toggle("is-disabled", !enabled);

    const autoOn = effectiveAutoHotspot();
    const stopOn = effectiveStopWifi();
    dom.switchAutoHotspot.checked = autoOn;
    dom.switchStopWifi.checked = stopOn;

    const showNoTarget =
      enabled &&
      autoOn &&
      pending.device.op?.type !== "select" &&
      (pending.device.op?.type === "clear" || !hasConfiguredTarget(serverState.config));
    dom.noTargetHint.hidden = !showNoTarget;
  }

  function isDeviceSelected(device) {
    if (!serverState) {
      return false;
    }
    if (serverState.config.customTarget) {
      return false;
    }
    return device.selected;
  }

  function buildDeviceButton(device) {
    const btn = document.createElement("button");
    btn.type = "button";
    btn.className = "device-row";
    btn.setAttribute("role", "radio");

    const selected = isDeviceSelected(device);
    const macNorm = normalizeMac(device.address);
    btn.dataset.mac = macNorm;
    const isPendingSelect =
      pending.device.op?.type === "select" &&
      normalizeMac(pending.device.op.address) === macNorm;

    btn.setAttribute("aria-checked", selected ? "true" : "false");
    btn.disabled = !hasBridge;
    if (isPendingSelect) {
      btn.classList.add("is-pending");
      btn.setAttribute("aria-busy", "true");
    }

    const radio = document.createElement("span");
    radio.className = "radio-mark";
    radio.setAttribute("aria-hidden", "true");
    if (isPendingSelect) {
      const spinner = document.createElement("span");
      spinner.className = "radio-spinner";
      radio.appendChild(spinner);
    } else if (selected) {
      radio.appendChild(createCheckSvg());
    }
    btn.appendChild(radio);

    const body = document.createElement("span");
    body.className = "device-body";

    const nameEl = document.createElement("span");
    nameEl.className = "device-name";
    if (device.name) {
      nameEl.textContent = device.name;
    } else {
      nameEl.textContent = "未命名设备";
      nameEl.classList.add("is-unnamed");
    }
    body.appendChild(nameEl);

    const meta = document.createElement("span");
    meta.className = "device-meta";

    const macEl = document.createElement("span");
    macEl.className = "device-mac";
    macEl.textContent = device.address || "未知地址";
    meta.appendChild(macEl);

    const keyMeta = KEY_STATUS_META[device.keyStatus] || KEY_STATUS_META.unavailable;
    const keyBadge = document.createElement("span");
    keyBadge.className = `badge ${keyMeta.className}`;
    keyBadge.textContent = keyMeta.label;
    meta.appendChild(keyBadge);

    if (!device.bonded) {
      const cacheBadge = document.createElement("span");
      cacheBadge.className = "badge badge-neutral";
      cacheBadge.textContent = "未配对缓存";
      meta.appendChild(cacheBadge);
    }

    body.appendChild(meta);
    btn.appendChild(body);

    btn.addEventListener("click", () => handleSelectDevice(device));
    return btn;
  }

  function renderDevices() {
    if (!hasBridge) {
      dom.bondedCount.hidden = true;
      dom.clearDeviceBtn.hidden = true;
      dom.customTargetNotice.hidden = true;
      dom.missingSelectedNotice.hidden = true;
      dom.btErrorCard.hidden = true;
      dom.deviceSkeleton.hidden = true;
      dom.deviceRadiogroup.hidden = false;
      dom.bondedList.replaceChildren();
      dom.bondedEmptyText.textContent = "在 KernelSU WebUI 中打开后可查看并选择已配对设备。";
      dom.bondedEmpty.hidden = false;
      dom.unbondedSection.hidden = true;
      return;
    }

    if (!serverState) {
      dom.bondedCount.hidden = true;
      dom.clearDeviceBtn.hidden = true;
      dom.customTargetNotice.hidden = true;
      dom.missingSelectedNotice.hidden = true;
      dom.btErrorCard.hidden = true;
      dom.deviceRadiogroup.hidden = true;
      dom.deviceSkeleton.hidden = Boolean(loadError);
      return;
    }

    dom.deviceSkeleton.hidden = true;

    const cfg = serverState.config;
    const configured = hasConfiguredTarget(cfg);
    const isClearing = pending.device.op?.type === "clear";
    dom.clearDeviceBtn.hidden = !configured;
    dom.clearDeviceBtn.disabled = isClearing;
    dom.clearDeviceBtn.textContent = isClearing ? "正在清除…" : "清除选择";

    if (cfg.customTarget) {
      dom.customTargetCounts.textContent = `IRK ${cfg.irkCount} · MAC ${cfg.identityMacCount}`;
      dom.customTargetNotice.hidden = false;
    } else {
      dom.customTargetNotice.hidden = true;
    }

    if (serverState.btConfigError) {
      dom.bondedCount.hidden = true;
      dom.missingSelectedNotice.hidden = true;
      dom.btErrorText.textContent = serverState.btConfigError;
      dom.btErrorCard.hidden = false;
      dom.deviceRadiogroup.hidden = true;
      return;
    }

    dom.btErrorCard.hidden = true;
    dom.deviceRadiogroup.hidden = false;

    const activeEl = document.activeElement;
    const restoreFocus =
      activeEl instanceof HTMLElement &&
      activeEl.classList.contains("device-row") &&
      (typeof activeEl.matches !== "function" || activeEl.matches(":focus-visible"));
    const focusedMac = restoreFocus ? activeEl.dataset.mac || "" : "";

    const bonded = [];
    const unbonded = [];
    let hasMatchedSelected = false;
    let hasSelectedUnbonded = false;

    for (const device of serverState.devices) {
      if (device.selected && !cfg.customTarget) {
        hasMatchedSelected = true;
        if (!device.bonded) {
          hasSelectedUnbonded = true;
        }
      }
      if (device.bonded) {
        bonded.push(device);
      } else {
        unbonded.push(device);
      }
    }

    dom.bondedCount.textContent = String(bonded.length);
    dom.bondedCount.hidden = false;

    if (cfg.selectedAddress && !cfg.customTarget && !hasMatchedSelected) {
      dom.missingSelectedText.textContent = `当前已选设备 ${cfg.selectedAddress} 未出现在蓝牙列表中，可能已在系统设置中取消配对。`;
      dom.missingSelectedNotice.hidden = false;
    } else {
      dom.missingSelectedNotice.hidden = true;
    }

    dom.bondedList.replaceChildren(...bonded.map(buildDeviceButton));
    dom.bondedEmptyText.textContent =
      "未发现已配对的蓝牙设备。请先在系统蓝牙设置中与手机完成配对，再点击右上角刷新。";
    dom.bondedEmpty.hidden = bonded.length > 0;

    if (unbonded.length > 0) {
      if (hasSelectedUnbonded && !unbondedTouched) {
        unbondedExpanded = true;
      }
      dom.unbondedSection.hidden = false;
      dom.unbondedToggle.setAttribute("aria-expanded", unbondedExpanded ? "true" : "false");
      const baseLabel = unbondedExpanded
        ? `隐藏未配对缓存设备 (${unbonded.length})`
        : `显示未配对缓存设备 (${unbonded.length})`;
      dom.unbondedToggleLabel.textContent =
        hasSelectedUnbonded && !unbondedExpanded ? `${baseLabel} · 含当前已选` : baseLabel;
      dom.unbondedList.hidden = !unbondedExpanded;
      if (unbondedExpanded) {
        dom.unbondedList.replaceChildren(...unbonded.map(buildDeviceButton));
      } else {
        dom.unbondedList.replaceChildren();
      }
    } else {
      dom.unbondedSection.hidden = true;
      dom.unbondedList.replaceChildren();
    }

    if (focusedMac) {
      const candidates = dom.deviceRadiogroup.querySelectorAll(".device-row");
      for (const el of candidates) {
        if (el instanceof HTMLElement && el.dataset.mac === focusedMac) {
          el.focus({ preventScroll: true });
          break;
        }
      }
    }
  }

  function render() {
    dom.bridgeBanner.hidden = hasBridge;
    renderStatus();
    renderSwitches();
    renderDevices();
  }

  function cancelFollowUpRefresh() {
    if (followUpTimer !== null) {
      clearTimeout(followUpTimer);
      followUpTimer = null;
    }
  }

  function scheduleFollowUpRefresh() {
    cancelFollowUpRefresh();
    followUpTimer = setTimeout(() => {
      followUpTimer = null;
      if (inFlightMutations === 0) {
        refreshState({ silent: true });
      }
    }, FOLLOW_UP_REFRESH_MS);
  }

  async function refreshState({ silent = false } = {}) {
    if (!hasBridge || isRefreshing || inFlightMutations > 0) {
      return;
    }
    const startEpoch = mutationEpoch;
    isRefreshing = true;
    if (!serverState) {
      loadError = "";
    }
    renderStatus();
    if (!serverState) {
      renderDevices();
    }

    try {
      const nextState = await execUiState();
      if (inFlightMutations > 0 || mutationEpoch !== startEpoch) {
        return;
      }
      serverState = nextState;
      loadError = "";
    } catch (err) {
      if (inFlightMutations > 0 || mutationEpoch !== startEpoch) {
        return;
      }
      const message = err instanceof Error ? err.message : String(err);
      if (!serverState) {
        loadError = message || "读取状态失败";
      } else if (!silent) {
        showToast(`刷新失败：${message}`, "error");
      }
    } finally {
      isRefreshing = false;
      render();
    }
  }

  function enqueueMutation({ args, onStart, onSettle }) {
    if (!hasBridge || !serverState) {
      return;
    }
    cancelFollowUpRefresh();
    mutationEpoch += 1;
    inFlightMutations += 1;
    const seq = ++fieldSeq;
    onStart(seq);
    render();

    mutationQueue = mutationQueue.then(async () => {
      try {
        const nextState = await execUiApply(args);
        serverState = nextState;
        loadError = "";
        mutationEpoch += 1;
        onSettle(seq, true);
        if (nextState.reloaded) {
          needsFollowUpRefresh = true;
          showToast("已保存并通知守护进程");
        } else {
          showToast("已保存配置");
        }
      } catch (err) {
        mutationEpoch += 1;
        onSettle(seq, false);
        const message = err instanceof Error ? err.message : String(err);
        showToast(`保存失败：${message}`, "error");
      } finally {
        inFlightMutations -= 1;
        render();
        if (inFlightMutations === 0 && needsFollowUpRefresh) {
          needsFollowUpRefresh = false;
          scheduleFollowUpRefresh();
        }
      }
    });
  }

  function handleAutoHotspotChange() {
    const nextValue = dom.switchAutoHotspot.checked;
    enqueueMutation({
      args: [`-auto-hotspot=${nextValue ? "true" : "false"}`],
      onStart(seq) {
        pending.autoHotspot = { value: nextValue, seq };
      },
      onSettle(seq) {
        if (pending.autoHotspot.seq === seq) {
          pending.autoHotspot = { value: null, seq: 0 };
        }
      },
    });
  }

  function handleStopWifiChange() {
    const nextValue = dom.switchStopWifi.checked;
    enqueueMutation({
      args: [`-stop-hotspot-on-wifi=${nextValue ? "true" : "false"}`],
      onStart(seq) {
        pending.stopHotspotOnWifi = { value: nextValue, seq };
      },
      onSettle(seq) {
        if (pending.stopHotspotOnWifi.seq === seq) {
          pending.stopHotspotOnWifi = { value: null, seq: 0 };
        }
      },
    });
  }

  function handleSelectDevice(device) {
    if (!hasBridge || !serverState) {
      return;
    }
    const mac = normalizeMac(device.address);
    if (!MAC_PATTERN.test(mac)) {
      showToast("设备 MAC 地址格式无效", "error");
      return;
    }

    if (
      pending.device.op?.type === "select" &&
      normalizeMac(pending.device.op.address) === mac
    ) {
      return;
    }

    if (pending.device.op === null && isDeviceSelected(device)) {
      return;
    }

    enqueueMutation({
      args: ["-select-device", shellQuote(mac)],
      onStart(seq) {
        pending.device = { op: { type: "select", address: mac }, seq };
      },
      onSettle(seq) {
        if (pending.device.seq === seq) {
          pending.device = { op: null, seq: 0 };
        }
      },
    });
  }

  function handleClearDevice() {
    if (!hasBridge || !serverState) {
      return;
    }
    if (pending.device.op?.type === "clear") {
      return;
    }
    enqueueMutation({
      args: ["-clear-device"],
      onStart(seq) {
        pending.device = { op: { type: "clear" }, seq };
      },
      onSettle(seq) {
        if (pending.device.seq === seq) {
          pending.device = { op: null, seq: 0 };
        }
      },
    });
  }

  function bindEvents() {
    dom.refreshBtn.addEventListener("click", () => {
      refreshState({ silent: false });
    });

    dom.retryBtn.addEventListener("click", () => {
      refreshState({ silent: false });
    });

    dom.switchAutoHotspot.addEventListener("change", handleAutoHotspotChange);
    dom.switchStopWifi.addEventListener("change", handleStopWifiChange);
    dom.clearDeviceBtn.addEventListener("click", handleClearDevice);

    dom.unbondedToggle.addEventListener("click", () => {
      unbondedTouched = true;
      unbondedExpanded = !unbondedExpanded;
      renderDevices();
    });

    document.addEventListener("visibilitychange", () => {
      if (document.visibilityState === "visible" && inFlightMutations === 0) {
        refreshState({ silent: true });
      }
    });
  }

  function init() {
    hasBridge = typeof window.ksu?.exec === "function";
    binPath = hasBridge ? resolveBinaryPath() : DEFAULT_BIN;
    bindEvents();
    render();
    if (hasBridge) {
      refreshState({ silent: false });
    }
  }

  init();
})();
