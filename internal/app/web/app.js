"use strict";

const $ = (id) => document.getElementById(id);
const all = (selector, root = document) => Array.from(root.querySelectorAll(selector));

/** Builds an element. Text is always added as text, never as markup. */
function el(tag, props = {}, ...children) {
  const node = document.createElement(tag);
  for (const [key, value] of Object.entries(props)) {
    if (key.startsWith("on")) node.addEventListener(key.slice(2), value);
    else if (key in node) node[key] = value;
    else node.setAttribute(key, value);
  }
  node.append(...children.filter((c) => c !== null && c !== undefined && c !== false));
  return node;
}

const state = {
  token: "",
  info: { defaultDir: "", layers: [], version: "", os: "" },
  view: "lock",
  selections: { lock: [], unlock: [], verify: [], passwd: [] },
  running: false,
  preparing: false, // true while the form is being checked
  cancelled: false,
  jobId: "",
  lastDir: "",
};

/* ---------- Talking to the program ---------- */

class ApiError extends Error {}

function showGone(title, text) {
  if (title) $("gone-title").textContent = title;
  if (text) $("gone-text").textContent = text;
  all("dialog[open]").filter((d) => d.id !== "recovery").forEach((d) => d.close());
  // A recovery key that is on screen must stay readable.
  if (!$("recovery").open) $("gone").hidden = false;
}

async function api(method, path, body) {
  const options = { method, headers: { "X-MEE216-Token": state.token } };
  if (body instanceof Blob) options.body = body;
  else if (body !== undefined) {
    options.headers["Content-Type"] = "application/json";
    options.body = JSON.stringify(body);
  }
  let response;
  try {
    response = await fetch(path, options);
  } catch {
    throw new ApiError("MEE216 is not responding. Is it still running?");
  }
  const data = await response.json().catch(() => ({}));
  if (response.status === 401) showGone("This window is no longer connected", data.error);
  if (!response.ok) throw new ApiError(data.error || "Something went wrong.");
  return data;
}

/* ---------- Small helpers ---------- */

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
const baseName = (path) => path.replace(/[\\/]+$/, "").split(/[\\/]/).pop() || path;
const isLockedName = (name) => name.toLowerCase().endsWith(".mee216");

function size(bytes) {
  const units = ["bytes", "KB", "MB", "GB", "TB"];
  let i = 0;
  while (bytes >= 1024 && i < units.length - 1) { bytes /= 1024; i++; }
  return `${i ? bytes.toFixed(1) : bytes} ${units[i]}`;
}

function duration(seconds) {
  if (seconds < 60) return `${Math.max(1, Math.round(seconds))} seconds`;
  if (seconds < 3600) return `${Math.round(seconds / 60)} minutes`;
  return `${(seconds / 3600).toFixed(1)} hours`;
}

let noticeTimer;
function notice(text) {
  const box = $("notice");
  box.textContent = text;
  box.hidden = !text;
  clearTimeout(noticeTimer);
  if (text) {
    box.scrollIntoView({ block: "nearest" });
    noticeTimer = setTimeout(() => { box.hidden = true; }, 12000);
  }
}

async function copy(text, button) {
  const label = button.textContent;
  try {
    await navigator.clipboard.writeText(text);
    button.textContent = "Copied";
  } catch {
    button.textContent = "Select and copy by hand";
  }
  setTimeout(() => { button.textContent = label; }, 2500);
}

function download(name, text) {
  const url = URL.createObjectURL(new Blob([text], { type: "text/plain" }));
  const link = el("a", { href: url, download: name });
  link.click();
  setTimeout(() => URL.revokeObjectURL(url), 10000);
}

function ask(title, text, yes) {
  const dialog = $("confirm");
  $("confirm-title").textContent = title;
  $("confirm-text").textContent = text;
  $("confirm-yes").textContent = yes;
  dialog.returnValue = "";
  dialog.showModal();
  $("confirm-no").focus();
  return new Promise((resolve) => {
    dialog.addEventListener("close", () => resolve(dialog.returnValue === "yes"), { once: true });
  });
}

function showRecoveryKey(key) {
  const dialog = $("recovery");
  $("recovery-key").textContent = key;
  $("print-key").textContent = key;
  $("print-date").textContent = `Created ${new Date().toLocaleDateString()}`;
  $("recovery-saved").checked = false;
  $("recovery-done").disabled = true;
  dialog.showModal();
  return new Promise((resolve) => {
    $("recovery-done").onclick = () => {
      dialog.close();
      $("recovery-key").textContent = "";
      $("print-key").textContent = "";
      resolve();
    };
  });
}

/* ---------- File picker ---------- */

const picker = { mode: "", chosen: new Map(), current: "", parent: "", resolve: null, listing: null };

const pickerModes = {
  items: { title: "Choose files or folders to lock", ok: "Choose", multi: true },
  locked: { title: "Choose locked files", ok: "Choose", multi: true },
  file: { title: "Choose a keyfile", ok: "Choose", multi: false },
  folder: { title: "Choose a folder", ok: "Use this folder", multi: false },
  save: { title: "Where should the new keyfile go?", ok: "Create keyfile", multi: false },
};

/** Opens the file picker and resolves with the chosen paths, or null. */
function pick(mode) {
  picker.mode = mode;
  picker.chosen = new Map();
  $("picker-title").textContent = pickerModes[mode].title;
  $("picker-ok").textContent = pickerModes[mode].ok;
  $("picker-name-row").hidden = mode !== "save";
  $("picker-name").value = "my-mee216.key";
  $("picker").showModal();
  browse(state.lastDir);
  return new Promise((resolve) => { picker.resolve = resolve; });
}

function finishPick(value) {
  const resolve = picker.resolve;
  picker.resolve = null;
  if ($("picker").open) $("picker").close();
  if (resolve) resolve(value);
}

async function browse(path) {
  $("picker-error").textContent = "";
  try {
    const data = await api("GET", `/api/browse?path=${encodeURIComponent(path || "")}`);
    picker.listing = data;
    picker.current = data.path;
    picker.parent = data.parent;
    state.lastDir = data.path;
    picker.chosen = new Map();
    drawPicker();
  } catch (error) {
    $("picker-error").textContent = error.message;
    if (path && !picker.listing) browse("");
  }
}

function visibleEntries() {
  const showHidden = $("picker-hidden").checked;
  return picker.listing.entries.filter((e) => {
    if (e.hidden && !showHidden) return false;
    if (picker.mode === "folder" || picker.mode === "save") return e.dir;
    // Saved messages are .txt files that can also be unlocked.
    if (picker.mode === "locked") return e.dir || e.locked || e.name.toLowerCase().endsWith(".txt");
    return true;
  });
}

function drawPicker() {
  const data = picker.listing;
  $("picker-path").value = data.path;
  $("picker-up").disabled = !data.parent;
  $("picker-places").replaceChildren(...(data.places || []).map((p) =>
    el("li", {}, el("button", { type: "button", onclick: () => browse(p.path) }, p.name))));

  const mode = pickerModes[picker.mode];
  const rows = visibleEntries().map((entry) => {
    const selectable = (picker.mode === "items") ||
      (picker.mode === "locked" && !entry.dir) || (picker.mode === "file" && !entry.dir);
    const row = el("li");
    let box = null;
    const toggle = (on) => {
      if (!mode.multi) {
        picker.chosen.clear();
        all("li", $("picker-list")).forEach((li) => li.classList.remove("chosen"));
        all("input", $("picker-list")).forEach((i) => { i.checked = false; });
      }
      if (on) picker.chosen.set(entry.path, entry);
      else picker.chosen.delete(entry.path);
      box.checked = on;
      row.classList.toggle("chosen", on);
      updatePickerOk();
    };
    if (selectable) {
      box = el("input", { type: "checkbox", "aria-label": `Select ${entry.name}` });
      box.addEventListener("change", () => toggle(box.checked));
    }
    const open = el("button", {
      type: "button",
      onclick: () => (entry.dir ? browse(entry.path) : selectable && toggle(!box.checked)),
      ondblclick: () => {
        if (!entry.dir && selectable) { toggle(true); acceptPick(); }
      },
    }, `${entry.dir ? "\u{1F4C1}" : entry.locked ? "\u{1F512}" : "\u{1F4C4}"} ${entry.name}`);
    row.append(box || el("span", { className: "spacer" }), open,
      entry.dir ? "" : el("span", { className: "size" }, size(entry.size)));
    return row;
  });
  if (!rows.length) rows.push(el("li", { className: "empty" }, "Nothing to choose in this folder."));
  if (data.truncated) rows.push(el("li", { className: "empty" }, "This folder is very large; not everything is shown."));
  $("picker-list").replaceChildren(...rows);
  $("picker-list").scrollTop = 0;
  updatePickerOk();
}

function updatePickerOk() {
  const count = picker.chosen.size;
  const needsChoice = picker.mode !== "folder" && picker.mode !== "save";
  $("picker-ok").disabled = needsChoice && count === 0;
  $("picker-ok").textContent = pickerModes[picker.mode].ok + (count > 1 ? ` ${count} items` : "");
}

function acceptPick() {
  if (picker.mode === "folder") return finishPick([picker.current]);
  if (picker.mode === "save") {
    const name = $("picker-name").value.trim();
    if (!name || /[\\/]/.test(name)) {
      $("picker-error").textContent = "Type a simple file name.";
      return;
    }
    const separator = state.info.os === "windows" ? "\\" : "/";
    return finishPick([picker.current.replace(/[\\/]$/, "") + separator + name]);
  }
  if (picker.chosen.size) finishPick(Array.from(picker.chosen.values()));
}

async function createKeyfile(targetId) {
  const chosen = await pick("save");
  if (!chosen) return;
  try {
    const made = await api("POST", "/api/keyfile", { path: chosen[0] });
    if (targetId) $(targetId).value = made.path;
    notice(`Keyfile created: ${made.path}. Keep a backup: without it, files that require it cannot be opened.`);
  } catch (error) {
    notice(error.message);
  }
}

/* ---------- Lock, unlock, check, change password ---------- */

const modes = {
  lock: {
    title: "Lock files and folders",
    intro: "Choose what to protect, make a password, and press Lock. Your originals are kept unless you ask otherwise.",
    go: "Lock", doing: "Locking", pick: "items",
    drop: "or drag and drop files here (results go to your Downloads folder)",
  },
  unlock: {
    title: "Unlock files",
    intro: "Choose locked files and enter the password. Nothing existing is ever overwritten.",
    go: "Unlock", doing: "Unlocking", pick: "locked",
    drop: "or drag and drop locked files here (results go to your Downloads folder)",
  },
  verify: {
    title: "Check locked files",
    intro: "Confirms that a locked file is complete, untampered and opens with your password. Nothing is written to disk.",
    go: "Check", doing: "Checking", pick: "locked",
    drop: "or drag and drop locked files here",
  },
  passwd: {
    title: "Change a password",
    intro: "The file is locked again with new settings. Old recovery keys stop working, and older copies or backups still open with the old password.",
    go: "Change password", doing: "Changing password for", pick: "locked",
    drop: "Choose files with the button, so they can be updated where they are.",
  },
};

const selection = () => state.selections[state.view];

function clearSecrets() {
  for (const id of ["open-password", "open-recovery", "new-password", "new-confirm"]) $(id).value = "";
  all("#view-task [data-reveal]").forEach((button) => setReveal(button, false));
  $("copy-new").hidden = true;
  updateStrength();
}

function showView(view) {
  if (state.running || state.preparing) {
    notice("Please wait for the current task to finish, or cancel it.");
    return;
  }
  const changed = view !== state.view;
  state.view = view;
  all("nav button").forEach((b) => {
    if (b.dataset.view === view) b.setAttribute("aria-current", "page");
    else b.removeAttribute("aria-current");
  });
  const mode = modes[view];
  $("view-task").hidden = !mode;
  $("view-message").hidden = view !== "message";
  $("view-tools").hidden = view !== "tools";
  $("view-help").hidden = view !== "help";
  notice("");
  if (!mode) return;

  if (changed) {
    clearSecrets();
    $("results").replaceChildren();
    $("use-recovery").checked = false;
    $("open-keyfile").value = "";
    $("new-keyfile").value = "";
    $("delete-originals").checked = false;
  }
  $("task-title").textContent = mode.title;
  $("task-intro").textContent = mode.intro;
  $("go").textContent = mode.go;
  $("drop-hint").textContent = mode.drop;
  all("#view-task [data-show]").forEach((node) => {
    node.hidden = !node.dataset.show.split(" ").includes(view);
  });
  $("open-title").textContent = view === "passwd" ? "Enter the current password" : "Enter the password";
  $("new-title").textContent = view === "passwd" ? "Create the new password" : "Create a password";
  $("new-step").textContent = view === "passwd" ? "3" : "2";
  drawSelection();
  toggleRecovery();
}

function toggleRecovery() {
  const on = $("use-recovery").checked;
  $("open-password-row").hidden = on;
  $("open-keyfile-row").hidden = on;
  $("open-recovery-row").hidden = !on;
}

function drawSelection() {
  const items = selection();
  if (!items) return;
  $("selection").replaceChildren(...items.map((item, index) => {
    const tags = [];
    if (item.folder) tags.push("Folder");
    if (item.file) tags.push("Dropped");
    if (item.info?.needsKeyfile) tags.push("Needs keyfile");
    if (item.info?.hasRecovery) tags.push("Has recovery key");
    const where = item.file ? size(item.file.size) : item.path;
    return el("li", {},
      el("span", { className: "name" }, item.name, el("span", { className: "where" }, where),
        item.info && !item.info.locked ? el("span", { className: "error" }, ` ${item.info.reason}`) : null),
      ...tags.map((t) => el("span", { className: "tag" }, t)),
      el("button", {
        type: "button", "aria-label": `Remove ${item.name}`,
        onclick: () => { items.splice(index, 1); drawSelection(); },
      }, "Remove"));
  }));

  const needsKeyfile = state.view !== "lock" && items.some((i) => i.info?.needsKeyfile);
  const needs = $("needs");
  needs.hidden = !needsKeyfile;
  needs.textContent = "A chosen file also needs its keyfile. Pick it below.";

  const dropped = items.some((i) => i.file);
  $("dest").placeholder = dropped ? `Default: ${state.info.defaultDir}` : "Default: next to each original";
  $("delete-originals").disabled = dropped && items.every((i) => i.file);
}

async function inspect(item, list) {
  try {
    item.info = item.file
      ? await api("POST", "/api/inspect", item.file.slice(0, 1024))
      : await api("GET", `/api/inspect?path=${encodeURIComponent(item.path)}`);
    // A saved text message is not a binary locked file, but it still opens.
    if (!item.info.locked && item.name.toLowerCase().endsWith(".txt")) item.info = null;
  } catch {
    item.info = null;
  }
  if (selection() === list) drawSelection();
}

function addItems(view, items) {
  const list = state.selections[view];
  for (const item of items) {
    const duplicate = list.some((old) => (item.path ? old.path === item.path
      : old.file && old.name === item.name && old.file.size === item.file.size &&
        old.file.lastModified === item.file.lastModified));
    if (duplicate) continue;
    list.push(item);
    if (view !== "lock") inspect(item, list);
  }
  $("results").replaceChildren();
  drawSelection();
}

async function chooseItems() {
  const view = state.view;
  const chosen = await pick(modes[view].pick);
  if (chosen) addItems(view, chosen.map((e) => ({ name: e.name, path: e.path, folder: e.dir })));
}

function handleDrop(event) {
  event.preventDefault();
  $("dropzone").classList.remove("over");
  if (state.running || $("picker").open || !modes[state.view]) return;
  if (state.view === "passwd") {
    notice("To change a password, pick the file with “Choose from this computer” so it can be updated in place.");
    return;
  }
  const files = [];
  let folders = 0;
  for (const entry of Array.from(event.dataTransfer.items || [])) {
    if (entry.kind !== "file") continue;
    if (entry.webkitGetAsEntry?.()?.isDirectory) { folders++; continue; }
    const file = entry.getAsFile();
    if (file) files.push(file);
  }
  // Dropping locked files on the Lock page almost always means "open these".
  if (state.view === "lock" && files.length && files.every((f) => isLockedName(f.name))) {
    showView("unlock");
    notice("Those files are already locked, so this is the Unlock page.");
  }
  addItems(state.view, files.map((file) => ({ name: file.name, file })));
  if (folders) notice("To lock a folder, use “Choose from this computer” and tick the folder.");
}

let strengthRequest = 0;
async function updateStrength() {
  const password = $("new-password").value;
  const box = $("new-strength");
  const text = box.querySelector("p");
  const request = ++strengthRequest;
  if (!password) {
    box.dataset.score = "none";
    text.textContent = "Several random words make a password that is strong and easy to type.";
    return;
  }
  try {
    const s = await api("POST", "/api/strength", { password });
    if (request !== strengthRequest) return;
    box.dataset.score = String(s.score);
    text.textContent = `${s.label}. ${s.advice}`;
  } catch { /* the meter is only a guide */ }
}

function setReveal(button, show) {
  for (const id of button.dataset.reveal.split(" ")) $(id).type = show ? "text" : "password";
  button.textContent = show ? "Hide" : "Show";
}

async function confirmWeak(password) {
  const s = await api("POST", "/api/strength", { password });
  if (s.score >= 2) return true;
  return ask("That password is weak",
    "Someone could guess it, and 16 layers cannot protect against a correct guess. A suggested passphrase is much safer.",
    "Use it anyway");
}

/** Checks the form and returns the request shared by every job, or null. */
async function prepare() {
  const view = state.view;
  if (!selection().length) { notice("First choose what to work on."); return null; }
  const request = { op: view };
  if (view !== "lock") {
    if ($("use-recovery").checked) {
      request.recoveryKey = $("open-recovery").value.trim();
      if (!request.recoveryKey) { notice("Enter your recovery key."); $("open-recovery").focus(); return null; }
    } else {
      request.password = $("open-password").value;
      request.keyfile = $("open-keyfile").value;
      if (!request.password) { notice("Enter the password."); $("open-password").focus(); return null; }
    }
  }
  if (view === "lock" || view === "passwd") {
    const password = $("new-password").value;
    if (!password) { notice("Create a password."); $("new-password").focus(); return null; }
    if (password !== $("new-confirm").value) {
      notice("The two passwords do not match.");
      $("new-confirm").focus();
      return null;
    }
    if (!(await confirmWeak(password))) return null;
    if (view === "lock") {
      request.password = password;
      request.keyfile = $("new-keyfile").value;
      request.hideName = $("hide-name").checked;
      request.deleteOriginal = $("delete-originals").checked && !$("delete-originals").disabled;
    } else {
      request.newPassword = password;
      request.newKeyfile = $("new-keyfile").value;
    }
    request.level = Number($("level").value);
    request.wantRecovery = $("want-recovery").checked;
    if (request.deleteOriginal && !(await ask("Delete the originals?",
      "After each locked copy has been read back and checked, the original is deleted for good (not moved to the bin). Traces may still remain on the disk or in backups. Without your password or recovery key, the data is then lost.",
      "Lock and delete originals"))) return null;
  }
  if (view === "lock" || view === "unlock") request.dest = $("dest").value;
  return request;
}

function showProgress(status, label, started) {
  $("run-label").textContent = label;
  const bar = $("run-bar");
  if (status && status.total > 0 && status.done > 0) {
    bar.value = Math.floor((status.done / status.total) * 1000);
    const elapsed = (Date.now() - started) / 1000;
    let detail = `${size(status.done)} of ${size(status.total)}`;
    if (elapsed > 2 && status.done < status.total) {
      detail += `, about ${duration((status.total - status.done) / (status.done / elapsed))} left`;
    }
    $("run-detail").textContent = detail;
  } else {
    bar.removeAttribute("value"); // an indeterminate bar while the key is derived
    $("run-detail").textContent = "Preparing the key. This is slow on purpose, to slow down attackers.";
  }
}

/** Runs one job to its end, reporting each status. */
async function runJob(request, file, onStatus) {
  let status = await api("POST", "/api/jobs", request);
  state.jobId = status.id;
  if (state.cancelled) await api("DELETE", `/api/jobs/${status.id}`);
  let uploadFailed = false;
  if (file && !state.cancelled) {
    // The answer arrives through polling; this only delivers the data.
    fetch(`/api/jobs/${status.id}/data`, { method: "PUT", headers: { "X-MEE216-Token": state.token }, body: file })
      .catch(() => { uploadFailed = true; });
  }
  let waited = 0;
  while (status.state === "waiting" || status.state === "running") {
    await sleep(250);
    status = await api("GET", `/api/jobs/${status.id}`);
    onStatus(status);
    if (status.state === "waiting" && (uploadFailed || ++waited > 120)) {
      await api("DELETE", `/api/jobs/${status.id}`);
      throw new ApiError("The dropped file could not be read. Try “Choose from this computer”.");
    }
  }
  return status;
}

function resultCard(op, item) {
  const name = baseName(item.input);
  if (item.error) {
    return el("div", { className: "card result failed" },
      el("div", {}, el("p", {}, el("strong", {}, `Could not finish: ${name}`)),
        el("p", { className: "detail" }, item.error)));
  }
  const headline = { lock: "Locked", unlock: "Unlocked", verify: "Intact", passwd: "Password changed" }[op];
  const details = [];
  if (item.output) details.push(item.output);
  if (item.summary) {
    const s = item.summary;
    details.push(`Contains ${s.isFolder ? "the folder" : "the file"} “${s.name}”: ${s.files} file(s), ${size(s.bytes)}.`);
  }
  if (item.originalDeleted) details.push("The original was deleted.");
  if (item.warning) details.push(`Note: ${item.warning}.`);
  if (item.skipped?.length) {
    details.push(`Not included, because they are links or special files: ${item.skipped.join(", ")}`);
  }
  const caution = item.warning || item.skipped?.length;
  return el("div", { className: `card result${caution ? " caution" : ""}` },
    el("div", {}, el("p", {}, el("strong", {}, `${headline}: ${name}`)),
      ...details.map((d) => el("p", { className: "detail" }, d))),
    item.output ? el("button", {
      type: "button",
      onclick: () => api("POST", "/api/reveal", { path: item.output }).catch((e) => notice(e.message)),
    }, "Show in folder") : null);
}

async function runTask(event) {
  event.preventDefault();
  if (state.running || state.preparing) return;
  notice("");
  let request;
  state.preparing = true;
  try {
    request = await prepare();
  } catch (error) {
    notice(error.message);
    return;
  } finally {
    state.preparing = false;
  }
  if (!request) return;

  const view = state.view;
  const items = selection().slice();
  const onDisk = items.filter((i) => !i.file);
  // Chosen paths run as one job; each dropped file is a job of its own.
  const jobs = [];
  if (onDisk.length) jobs.push({ items: onDisk, extra: { paths: onDisk.map((i) => i.path) } });
  for (const item of items.filter((i) => i.file)) {
    jobs.push({ items: [item], file: item.file, extra: { upload: { name: item.name, size: item.file.size } } });
  }

  state.running = true;
  state.cancelled = false;
  $("task-fields").disabled = true;
  $("run").hidden = false;
  $("cancel").disabled = false;
  $("results").replaceChildren();
  $("run").scrollIntoView({ block: "nearest" });

  let recoveryKey = "";
  let finished = 0;
  let succeeded = 0;
  const done = new Set();
  try {
    for (const job of jobs) {
      if (state.cancelled) break;
      let started = Date.now();
      let index = -1;
      let shown = 0;
      const report = (status) => {
        if (status.index !== index) { index = status.index; started = Date.now(); }
        recoveryKey = status.recoveryKey || recoveryKey;
        const current = job.items[status.index] || job.items[0];
        showProgress(status, `${modes[view].doing} ${current.name} (${finished + status.index + 1} of ${items.length})`, started);
        for (; shown < (status.items || []).length; shown++) {
          const result = status.items[shown];
          $("results").append(resultCard(view, result));
          if (!result.error) { succeeded++; done.add(job.items[shown]); }
        }
      };
      showProgress(null, `${modes[view].doing} ${job.items[0].name}`, started);
      const extra = { ...job.extra };
      if (recoveryKey) extra.newRecoveryKey = recoveryKey;
      try {
        report(await runJob({ ...request, ...extra }, job.file, report));
      } catch (error) {
        $("results").append(resultCard(view, { input: job.items[0].name, error: error.message }));
      }
      finished += job.items.length;
    }
  } finally {
    state.running = false;
    state.jobId = "";
    $("task-fields").disabled = false;
    $("run").hidden = true;
    if (state.cancelled) {
      $("results").prepend(el("p", { className: "notice" },
        succeeded ? "Cancelled. The items listed below were finished first; the rest were not changed."
          : "Cancelled. Nothing was changed."));
    }
    // Keep failed items selected, so that they can be tried again.
    state.selections[view] = state.selections[view].filter((i) => !done.has(i));
    if (succeeded === items.length) clearSecrets();
    drawSelection();
    if (recoveryKey) await showRecoveryKey(recoveryKey);
    request = null;
  }
}

async function cancelTask() {
  state.cancelled = true;
  $("cancel").disabled = true;
  $("run-detail").textContent = "Cancelling...";
  if (state.jobId) await api("DELETE", `/api/jobs/${state.jobId}`).catch(() => {});
}

/* ---------- Messages ---------- */

const messageOp = () => document.querySelector('input[name="message-op"]:checked').value;

function updateMessageMode() {
  const op = messageOp();
  all("[data-message]").forEach((n) => { n.hidden = n.dataset.message !== op; });
  $("message-in-label").textContent = op === "lock" ? "Your message" : "Paste the locked message";
  $("message-go").textContent = op === "lock" ? "Lock message" : "Unlock message";
  $("message-result").hidden = true;
  $("message-out").value = "";
}

async function runMessage(event) {
  event.preventDefault();
  notice("");
  const op = messageOp();
  const text = $("message-in").value;
  const secret = $("message-password").value;
  if (!text) return notice(op === "lock" ? "Type a message first." : "Paste the locked message first.");
  if (!secret) return notice("Enter a password.");
  const request = { op, text };
  try {
    if (op === "lock") {
      if (secret !== $("message-confirm").value) return notice("The two passwords do not match.");
      if (!(await confirmWeak(secret))) return;
      request.password = secret;
      request.wantRecovery = $("message-recovery").checked;
      request.level = 1;
    } else if ($("message-use-recovery").checked) {
      request.recoveryKey = secret.trim();
    } else {
      request.password = secret;
    }
    $("message-fields").disabled = true;
    $("message-go").textContent = "Working...";
    const result = await api("POST", "/api/text", request);
    $("message-out").value = result.text;
    $("message-out-label").textContent = op === "lock" ? "Locked message" : "Unlocked message";
    $("message-result").hidden = false;
    $("message-password").value = "";
    $("message-confirm").value = "";
    if (op === "lock") $("message-in").value = "";
    if (result.recoveryKey) await showRecoveryKey(result.recoveryKey);
    $("message-result").scrollIntoView({ block: "nearest" });
  } catch (error) {
    notice(error.message);
  } finally {
    $("message-fields").disabled = false;
    $("message-go").textContent = messageOp() === "lock" ? "Lock message" : "Unlock message";
  }
}

/* ---------- Theme ---------- */

function applyTheme(theme) {
  if (theme === "auto") delete document.documentElement.dataset.theme;
  else document.documentElement.dataset.theme = theme;
  $("theme").textContent = `Theme: ${theme}`;
  // A cookie survives restarts; the address (and so local storage) changes each time.
  document.cookie = `mee216_theme=${theme}; SameSite=Strict; Path=/; Max-Age=31536000`;
}

const currentTheme = () => /(?:^|; )mee216_theme=(light|dark)/.exec(document.cookie)?.[1] || "auto";

/* ---------- Start ---------- */

function wire() {
  all("nav button").forEach((b) => b.addEventListener("click", () => showView(b.dataset.view)));
  $("theme").addEventListener("click", () => {
    applyTheme({ auto: "light", light: "dark", dark: "auto" }[currentTheme()]);
  });
  $("quit").addEventListener("click", async () => {
    if (state.running && !(await ask("Quit while working?",
      "The current task will be cancelled. Finished files are kept.", "Quit"))) return;
    state.cancelled = true;
    try { await api("POST", "/api/quit"); } catch { /* already gone */ }
    state.running = false;
    state.token = "";
    sessionStorage.removeItem("mee216");
    showGone("MEE216 has closed", "You can close this tab.");
  });

  all("[data-reveal]").forEach((b) => b.addEventListener("click", () => setReveal(b, b.textContent === "Show")));
  all("[data-clear]").forEach((b) => b.addEventListener("click", () => { $(b.dataset.clear).value = ""; }));
  all("[data-pick-keyfile]").forEach((b) => b.addEventListener("click", async () => {
    const chosen = await pick("file");
    if (chosen) $(b.dataset.pickKeyfile).value = chosen[0].path;
  }));
  all("[data-create-keyfile]").forEach((b) => b.addEventListener("click", () => createKeyfile(b.dataset.createKeyfile)));
  $("choose-dest").addEventListener("click", async () => {
    const chosen = await pick("folder");
    if (chosen) $("dest").value = chosen[0];
  });

  $("choose").addEventListener("click", chooseItems);
  $("use-recovery").addEventListener("change", toggleRecovery);
  $("new-password").addEventListener("input", () => { $("copy-new").hidden = true; updateStrength(); });
  $("suggest").addEventListener("click", async () => {
    try {
      const made = await api("POST", "/api/genpass", { kind: "words" });
      $("new-password").value = made.password;
      $("new-confirm").value = made.password;
      setReveal(document.querySelector('[data-reveal="new-password new-confirm"]'), true);
      $("copy-new").hidden = false;
      await updateStrength();
      notice("Save this passphrase now, for example in a password manager. It cannot be recovered later.");
    } catch (error) {
      notice(error.message);
    }
  });
  $("copy-new").addEventListener("click", (e) => copy($("new-password").value, e.target));
  $("task-form").addEventListener("submit", runTask);
  $("cancel").addEventListener("click", cancelTask);

  // Without these, dropping a file anywhere would make the browser open it.
  document.addEventListener("dragover", (event) => {
    event.preventDefault();
    if (modes[state.view] && !state.running) $("dropzone").classList.add("over");
  });
  document.addEventListener("dragleave", (event) => {
    if (!event.relatedTarget) $("dropzone").classList.remove("over");
  });
  document.addEventListener("drop", handleDrop);

  $("picker-ok").addEventListener("click", acceptPick);
  $("picker-cancel").addEventListener("click", () => finishPick(null));
  $("picker").addEventListener("close", () => { if (picker.resolve) finishPick(null); });
  $("picker-up").addEventListener("click", () => browse(picker.parent));
  $("picker-go").addEventListener("click", () => browse($("picker-path").value));
  $("picker-hidden").addEventListener("change", () => { picker.chosen.clear(); drawPicker(); });
  $("picker-path").addEventListener("keydown", (e) => {
    if (e.key === "Enter") { e.preventDefault(); browse(e.target.value); }
  });
  $("picker-name").addEventListener("keydown", (e) => {
    if (e.key === "Enter") { e.preventDefault(); acceptPick(); }
  });

  $("confirm-yes").addEventListener("click", () => $("confirm").close("yes"));
  $("confirm-no").addEventListener("click", () => $("confirm").close("no"));

  // The recovery key window closes only after the person says it is saved.
  $("recovery").addEventListener("cancel", (e) => e.preventDefault());
  $("recovery").addEventListener("keydown", (e) => { if (e.key === "Escape") e.preventDefault(); });
  $("recovery").addEventListener("close", () => {
    if ($("recovery-key").textContent) $("recovery").showModal();
  });
  $("recovery-done").addEventListener("click", () => { $("recovery-key").textContent = ""; }, true);
  $("recovery-saved").addEventListener("change", (e) => { $("recovery-done").disabled = !e.target.checked; });
  $("recovery-copy").addEventListener("click", (e) => copy($("recovery-key").textContent, e.target));
  $("recovery-save").addEventListener("click", () => download("MEE216-recovery-key.txt",
    `MEE216 recovery key\nCreated ${new Date().toLocaleString()}\n\n${$("recovery-key").textContent}\n\nKeep this private, and away from the locked files.\n`));
  $("recovery-print").addEventListener("click", () => window.print());

  all('input[name="message-op"]').forEach((r) => r.addEventListener("change", updateMessageMode));
  $("message-form").addEventListener("submit", runMessage);
  $("message-copy").addEventListener("click", (e) => copy($("message-out").value, e.target));
  $("message-save").addEventListener("click", () =>
    download(messageOp() === "lock" ? "locked-message.txt" : "message.txt", $("message-out").value));
  $("message-clear").addEventListener("click", () => {
    for (const id of ["message-in", "message-out", "message-password", "message-confirm"]) $(id).value = "";
    $("message-result").hidden = true;
  });

  $("gen-kind").addEventListener("change", () => {
    $("gen-length").value = $("gen-kind").value === "words" ? 6 : 20;
  });
  $("gen").addEventListener("click", async () => {
    try {
      const made = await api("POST", "/api/genpass",
        { kind: $("gen-kind").value, length: Math.trunc(Number($("gen-length").value)) || 0 });
      $("gen-out").value = made.password;
      $("gen-note").textContent = `Strength: ${made.label}.`;
    } catch (error) {
      notice(error.message);
    }
  });
  $("gen-copy").addEventListener("click", (e) => copy($("gen-out").value, e.target));
  $("selftest").addEventListener("click", async () => {
    $("selftest").disabled = true;
    $("selftest-result").textContent = "Testing...";
    try {
      const r = await api("POST", "/api/selftest");
      $("selftest-result").textContent = r.ok ? "Passed. This copy works correctly."
        : `FAILED. Do not use this copy. ${r.error}`;
    } catch (error) {
      $("selftest-result").textContent = error.message;
    }
    $("selftest").disabled = false;
  });

  window.addEventListener("beforeunload", (event) => {
    if (state.running || $("recovery").open) event.preventDefault();
  });
}

async function connect() {
  const params = new URLSearchParams(location.hash.slice(1));
  const code = params.get("code");
  const toOpen = params.getAll("open");
  history.replaceState(null, "", location.pathname); // drop the code from history
  if (code) {
    const session = await api("POST", "/api/session", { code });
    state.token = session.token;
    sessionStorage.setItem("mee216", session.token);
  } else {
    state.token = sessionStorage.getItem("mee216") || "";
  }
  state.info = await api("GET", "/api/state");
  return toOpen;
}

async function start() {
  applyTheme(currentTheme());
  wire();
  let toOpen;
  try {
    toOpen = await connect();
  } catch (error) {
    showGone("MEE216 could not connect", `${error.message} Start MEE216 again to get a new window.`);
    return;
  }
  $("version").textContent = state.info.version;
  $("layers").replaceChildren(...state.info.layers.map((name) => el("li", {}, name)));

  const locked = toOpen.filter(isLockedName);
  const view = locked.length && locked.length === toOpen.length ? "unlock" : "lock";
  state.view = view;
  showView(view);
  addItems(view, toOpen.map((path) => ({ name: baseName(path), path })));

  setInterval(async () => {
    if (!state.token || !$("gone").hidden) return;
    try { await api("POST", "/api/ping"); } catch (error) { showGone("MEE216 is not running", error.message); }
  }, 20000);
}

start();
