// Copyright 2026 mortally4634. SPDX-License-Identifier: AGPL-3.0-or-later (HWABAG modifier, see LICENSE)

"use strict";

const $ = (id) => document.getElementById(id);
const all = (selector, root = document) => Array.from(root.querySelectorAll(selector));
const on = (id, event, handler) => $(id).addEventListener(event, handler);

/** Builds an element. Text is always added as text, never as markup. */
function el(tag, props = {}, ...children) {
  const node = Object.assign(document.createElement(tag), props);
  node.append(...children.filter(Boolean));
  return node;
}
const button = (label, onclick) => el("button", { type: "button", onclick }, label);

const state = {
  token: "", info: {}, view: "lock", jobId: "", lastDir: "",
  selections: { lock: [], unlock: [], verify: [], passwd: [] },
  running: false, preparing: false, cancelled: false,
};

/* Talking to the program */

function showGone(title, text) {
  if (title) $("gone-title").textContent = title;
  if (text) $("gone-text").textContent = text;
  // A recovery key that is on screen must stay readable.
  if ($("recovery").open) return;
  all("dialog[open]").forEach((d) => d.close());
  all("body > :not(script)").forEach((n) => { n.hidden = n.id !== "gone"; });
}

async function api(method, path, body) {
  const options = { method, headers: { "X-MEE216-Token": state.token } };
  if (body !== undefined) options.body = body instanceof Blob ? body : JSON.stringify(body);
  let response;
  try {
    response = await fetch(path, options);
  } catch {
    throw new Error("MEE216 is not responding. Is it still running?");
  }
  const data = await response.json().catch(() => ({}));
  if (response.status === 401) showGone("This window is no longer connected", data.error);
  if (!response.ok) throw new Error(data.error || "Something went wrong.");
  return data;
}

/* Small helpers */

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

function notice(text) {
  $("notice").replaceChildren(el("strong", {}, text));
  $("notice").hidden = !text;
  if (text) $("notice").scrollIntoView({ block: "nearest" });
}

async function copy(text, source) {
  const label = source.textContent;
  try {
    await navigator.clipboard.writeText(text);
    source.textContent = "Copied";
  } catch {
    source.textContent = "Select and copy by hand";
  }
  setTimeout(() => { source.textContent = label; }, 2500);
}

function download(name, text) {
  const url = URL.createObjectURL(new Blob([text], { type: "text/plain" }));
  el("a", { href: url, download: name }).click();
  setTimeout(() => URL.revokeObjectURL(url), 10000);
}

function ask(title, text, yes) {
  const dialog = $("confirm");
  $("confirm-title").textContent = title;
  $("confirm-text").textContent = text;
  $("confirm-yes").textContent = yes;
  dialog.returnValue = "";
  dialog.showModal();
  return new Promise((resolve) => {
    dialog.addEventListener("close", () => resolve(dialog.returnValue === "yes"), { once: true });
  });
}

function showRecoveryKey(key) {
  const dialog = $("recovery");
  $("recovery-key").textContent = $("print-key").textContent = key;
  $("print-date").textContent = `Created ${new Date().toLocaleDateString()}`;
  $("recovery-saved").checked = false;
  $("recovery-done").disabled = true;
  dialog.showModal();
  return new Promise((resolve) => {
    $("recovery-done").onclick = () => {
      $("recovery-key").textContent = $("print-key").textContent = "";
      dialog.close();
      resolve();
    };
  });
}

/* File picker */

const picker = { mode: "", chosen: new Map(), listing: null, resolve: null };

const pickerModes = {
  items: { title: "Choose files or folders to lock", ok: "Choose", multi: true },
  locked: { title: "Choose locked files", ok: "Choose", multi: true },
  file: { title: "Choose a keyfile", ok: "Choose" },
  folder: { title: "Choose a folder", ok: "Use this folder" },
  save: { title: "Where should the new keyfile go?", ok: "Create keyfile" },
};

/** Opens the file picker and resolves with the chosen items, or null. */
function pick(mode) {
  picker.mode = mode;
  picker.listing = null;
  $("picker-title").textContent = pickerModes[mode].title;
  $("picker-name-row").hidden = mode !== "save";
  $("picker-name").value = "my-mee216.key";
  $("picker-list").replaceChildren();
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
    picker.listing = await api("GET", `/api/browse?path=${encodeURIComponent(path || "")}`);
    state.lastDir = picker.listing.path;
    drawPicker();
  } catch (error) {
    $("picker-error").textContent = error.message;
    if (path && !picker.listing) browse("");
  }
}

function drawPicker() {
  const data = picker.listing;
  if (!data) return;
  const mode = picker.mode;
  const foldersOnly = mode === "folder" || mode === "save";
  picker.chosen = new Map();
  $("picker-path").value = data.path;
  $("picker-up").disabled = !data.parent;
  $("picker-places").replaceChildren(...(data.places || []).flatMap((p) =>
    [button(p.name, () => browse(p.path)), " "]));

  const rows = data.entries.filter((e) => {
    if (e.hidden && !$("picker-hidden").checked) return false;
    if (foldersOnly) return e.dir;
    // Saved messages are .txt files that can also be unlocked.
    if (mode === "locked") return e.dir || e.locked || e.name.toLowerCase().endsWith(".txt");
    return true;
  }).map((entry) => {
    const selectable = mode === "items" || ((mode === "locked" || mode === "file") && !entry.dir);
    const box = selectable && el("input", { type: "checkbox", ariaLabel: `Select ${entry.name}` });
    const choose = (yes) => {
      if (!pickerModes[mode].multi) {
        picker.chosen.clear();
        all("input", $("picker-list")).forEach((i) => { i.checked = false; });
      }
      if (yes) picker.chosen.set(entry.path, entry);
      else picker.chosen.delete(entry.path);
      box.checked = yes;
      updatePickerOk();
    };
    if (box) box.onchange = () => choose(box.checked);
    // A folder's name opens it; a file's name selects it.
    const name = entry.dir ? button(`${entry.name}/`, () => browse(entry.path))
      : button(entry.name, () => box && choose(!box.checked));
    return el("li", {}, box, " ", name, entry.dir ? "" : ` ${size(entry.size)}`);
  });
  if (!rows.length) rows.push(el("li", {}, "Nothing to choose in this folder."));
  if (data.truncated) rows.push(el("li", {}, "This folder is very large; not everything is shown."));
  $("picker-list").replaceChildren(...rows);
  updatePickerOk();
}

function updatePickerOk() {
  const count = picker.chosen.size;
  const needsChoice = picker.mode !== "folder" && picker.mode !== "save";
  $("picker-ok").disabled = needsChoice && count === 0;
  $("picker-ok").textContent = pickerModes[picker.mode].ok + (count > 1 ? ` ${count} items` : "");
}

function acceptPick() {
  if (!picker.listing) return;
  const folder = picker.listing.path;
  if (picker.mode === "folder") return finishPick([folder]);
  if (picker.mode === "save") {
    const name = $("picker-name").value.trim();
    if (!name || /[\\/]/.test(name)) {
      $("picker-error").textContent = "Type a simple file name.";
      return;
    }
    const separator = state.info.os === "windows" ? "\\" : "/";
    return finishPick([folder.replace(/[\\/]$/, "") + separator + name]);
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

/* Lock, unlock, check, change password */

const modes = {
  lock: {
    title: "Lock files and folders", go: "Lock", doing: "Locking", pick: "items",
    intro: "Choose what to protect and make a password. Originals are kept unless you ask otherwise.",
    drop: "or drop files on this page (results go to your Downloads folder)",
  },
  unlock: {
    title: "Unlock files", go: "Unlock", doing: "Unlocking", pick: "locked",
    intro: "Choose locked files and enter the password. Nothing existing is ever overwritten.",
    drop: "or drop locked files on this page (results go to your Downloads folder)",
  },
  verify: {
    title: "Check locked files", go: "Check", doing: "Checking", pick: "locked",
    intro: "Confirms that a locked file is complete, untampered and opens with your password. Nothing is written.",
    drop: "or drop locked files on this page",
  },
  passwd: {
    title: "Change a password", go: "Change password", doing: "Changing password for", pick: "locked",
    intro: "The file is locked again. Old recovery keys stop working, and older copies still open with the old password.",
    drop: "",
  },
};

const selection = () => state.selections[state.view];

function setReveal(box, show) {
  box.checked = show;
  for (const id of box.dataset.reveal.split(" ")) $(id).type = show ? "text" : "password";
}

function clearSecrets() {
  for (const id of ["open-password", "open-recovery", "new-password", "new-confirm"]) $(id).value = "";
  all("#view-task [data-reveal]").forEach((box) => setReveal(box, false));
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
  // The current section's button is greyed out.
  all("nav button").forEach((b) => { b.disabled = b.dataset.view === view; });
  const mode = modes[view];
  $("view-task").hidden = !mode;
  for (const other of ["message", "tools", "help"]) $(`view-${other}`).hidden = view !== other;
  notice("");
  if (!mode) return;

  if (changed) {
    clearSecrets();
    $("results").replaceChildren();
    $("use-recovery").checked = $("delete-originals").checked = false;
    $("open-keyfile").value = $("new-keyfile").value = "";
  }
  $("task-title").textContent = mode.title;
  $("task-intro").textContent = mode.intro;
  $("go").textContent = mode.go;
  $("drop-hint").textContent = mode.drop;
  all("#view-task [data-show]").forEach((node) => {
    node.hidden = !node.dataset.show.split(" ").includes(view);
  });
  $("open-title").textContent = view === "passwd" ? "Current password" : "Password";
  $("new-title").textContent = view === "passwd" ? "New password" : "Create a password";
  drawSelection();
  toggleRecovery();
}

function toggleRecovery() {
  const recovery = $("use-recovery").checked;
  $("open-password-row").hidden = recovery;
  $("open-recovery-row").hidden = !recovery;
}

function drawSelection() {
  const items = selection();
  if (!items) return;
  $("selection").replaceChildren(...items.map((item, index) => {
    const notes = [];
    if (item.file) notes.push(`dropped, ${size(item.file.size)}`);
    if (item.folder) notes.push("folder");
    if (item.info?.needsKeyfile) notes.push("needs keyfile");
    if (item.info?.hasRecovery) notes.push("has recovery key");
    if (item.info && !item.info.locked) notes.push(item.info.reason);
    return el("li", {}, item.path || item.name, notes.length ? ` (${notes.join(", ")}) ` : " ",
      button("Remove", () => { items.splice(index, 1); drawSelection(); }));
  }));
  $("needs").hidden = state.view === "lock" || !items.some((i) => i.info?.needsKeyfile);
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
  if (state.running || $("picker").open || !modes[state.view]) return;
  if (state.view === "passwd") {
    notice("To change a password, use “Choose from this computer” so the file can be updated in place.");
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
  const request = ++strengthRequest;
  if (!password) {
    $("new-strength").textContent = "Several random words make a password that is strong and easy to type.";
    return;
  }
  try {
    const s = await api("POST", "/api/strength", { password });
    if (request === strengthRequest) $("new-strength").textContent = `Strength: ${s.label}. ${s.advice}`;
  } catch { /* the advice is only a guide */ }
}

async function confirmWeak(password) {
  const s = await api("POST", "/api/strength", { password });
  return s.score >= 2 || ask("That password is weak",
    "Someone could guess it, and 16 layers cannot protect against a correct guess. A suggested passphrase is much safer.",
    "Use it anyway");
}

/** Checks the form and returns the request shared by every job, or null. */
async function prepare() {
  const view = state.view;
  const stop = (text, id) => { notice(text); if (id) $(id).focus(); return null; };
  if (!selection().length) return stop("First choose what to work on.");
  const request = { op: view };
  if (view !== "lock") {
    if ($("use-recovery").checked) {
      request.recoveryKey = $("open-recovery").value.trim();
      if (!request.recoveryKey) return stop("Enter your recovery key.", "open-recovery");
    } else {
      request.password = $("open-password").value;
      request.keyfile = $("open-keyfile").value;
      if (!request.password) return stop("Enter the password.", "open-password");
    }
  }
  if (view === "lock" || view === "passwd") {
    const password = $("new-password").value;
    if (!password) return stop("Create a password.", "new-password");
    if (password !== $("new-confirm").value) return stop("The two passwords do not match.", "new-confirm");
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
  if (status?.total > 0 && status.done > 0) {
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
      throw new Error("The dropped file could not be read. Try “Choose from this computer”.");
    }
  }
  return status;
}

function result(op, item) {
  const name = baseName(item.input);
  if (item.error) {
    return el("p", {}, el("strong", {}, `Could not finish: ${name}`), el("br"), item.error);
  }
  const headline = { lock: "Locked", unlock: "Unlocked", verify: "Intact", passwd: "Password changed" }[op];
  const details = [];
  if (item.output) details.push(item.output);
  if (item.summary) {
    const s = item.summary;
    details.push(`Contains ${s.isFolder ? "the folder" : "the file"} “${s.name}”: ${s.files} file(s), ${size(s.bytes)}.`);
  }
  if (item.originalDeleted) details.push("The original was deleted.");
  if (item.warning) details.push(`Warning: ${item.warning}.`);
  if (item.skipped?.length) {
    details.push(`Warning: not included, because they are links or special files: ${item.skipped.join(", ")}`);
  }
  return el("p", {}, el("strong", {}, `${headline}: ${name}`),
    ...details.flatMap((d) => [el("br"), d]), " ",
    item.output && button("Show in folder",
      () => api("POST", "/api/reveal", { path: item.output }).catch((e) => notice(e.message))));
}

const lockForm = (locked) => {
  all("#task-form fieldset, #go").forEach((n) => { n.disabled = locked; });
  all("#task-form details").forEach((n) => { n.inert = locked; });
};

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
  lockForm(true);
  $("run").hidden = false;
  $("cancel").disabled = false;
  $("results").replaceChildren();
  $("run").scrollIntoView({ block: "nearest" });

  let recoveryKey = "";
  let finished = 0;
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
          const outcome = status.items[shown];
          $("results").append(result(view, outcome));
          if (!outcome.error) done.add(job.items[shown]);
        }
      };
      showProgress(null, `${modes[view].doing} ${job.items[0].name}`, started);
      const extra = { ...job.extra };
      if (recoveryKey) extra.newRecoveryKey = recoveryKey;
      try {
        report(await runJob({ ...request, ...extra }, job.file, report));
      } catch (error) {
        $("results").append(result(view, { input: job.items[0].name, error: error.message }));
      }
      finished += job.items.length;
    }
  } finally {
    state.running = false;
    state.jobId = "";
    lockForm(false);
    $("run").hidden = true;
    if (state.cancelled) {
      notice(done.size ? "Cancelled. The items listed below were finished first; the rest were not changed."
        : "Cancelled. Nothing was changed.");
    }
    // Keep failed items selected, so that they can be tried again.
    state.selections[view] = state.selections[view].filter((i) => !done.has(i));
    if (done.size === items.length) clearSecrets();
    drawSelection();
    if (recoveryKey) await showRecoveryKey(recoveryKey);
  }
}

async function cancelTask() {
  state.cancelled = true;
  $("cancel").disabled = true;
  $("run-detail").textContent = "Cancelling...";
  if (state.jobId) await api("DELETE", `/api/jobs/${state.jobId}`).catch(() => {});
}

/* Messages */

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
      Object.assign(request, { password: secret, wantRecovery: $("message-recovery").checked, level: 1 });
    } else if ($("message-use-recovery").checked) {
      request.recoveryKey = secret.trim();
    } else {
      request.password = secret;
    }
    $("message-fields").disabled = true;
    $("message-go").textContent = "Working...";
    const reply = await api("POST", "/api/text", request);
    $("message-out").value = reply.text;
    $("message-result").hidden = false;
    $("message-password").value = $("message-confirm").value = "";
    if (op === "lock") $("message-in").value = "";
    if (reply.recoveryKey) await showRecoveryKey(reply.recoveryKey);
    $("message-result").scrollIntoView({ block: "nearest" });
  } catch (error) {
    notice(error.message);
  } finally {
    $("message-fields").disabled = false;
    $("message-go").textContent = messageOp() === "lock" ? "Lock message" : "Unlock message";
  }
}

/* Start */

function wire() {
  all("nav button").forEach((b) => b.addEventListener("click", () => showView(b.dataset.view)));
  on("quit", "click", async () => {
    if (state.running && !(await ask("Quit while working?",
      "The current task will be cancelled. Finished files are kept.", "Quit"))) return;
    state.cancelled = true;
    try { await api("POST", "/api/quit"); } catch { /* already gone */ }
    state.running = false;
    state.token = "";
    sessionStorage.removeItem("mee216");
    showGone("MEE216 has closed", "You can close this tab.");
  });

  all("[data-reveal]").forEach((box) => box.addEventListener("change", () => setReveal(box, box.checked)));
  all("[data-clear]").forEach((b) => b.addEventListener("click", () => { $(b.dataset.clear).value = ""; }));
  all("[data-pick-keyfile]").forEach((b) => b.addEventListener("click", async () => {
    const chosen = await pick("file");
    if (chosen) $(b.dataset.pickKeyfile).value = chosen[0].path;
  }));
  all("[data-create-keyfile]").forEach((b) => b.addEventListener("click", () => createKeyfile(b.dataset.createKeyfile)));
  on("choose-dest", "click", async () => {
    const chosen = await pick("folder");
    if (chosen) $("dest").value = chosen[0];
  });

  on("choose", "click", chooseItems);
  on("use-recovery", "change", toggleRecovery);
  on("new-password", "input", () => { $("copy-new").hidden = true; updateStrength(); });
  on("suggest", "click", async () => {
    try {
      const made = await api("POST", "/api/genpass", { kind: "words" });
      $("new-password").value = $("new-confirm").value = made.password;
      setReveal($("show-new"), true);
      $("copy-new").hidden = false;
      await updateStrength();
      notice("Save this passphrase now, for example in a password manager. It cannot be recovered later.");
    } catch (error) {
      notice(error.message);
    }
  });
  on("copy-new", "click", (e) => copy($("new-password").value, e.target));
  on("task-form", "submit", runTask);
  on("cancel", "click", cancelTask);

  // Without these, dropping a file anywhere would make the browser open it.
  document.addEventListener("dragover", (event) => event.preventDefault());
  document.addEventListener("drop", handleDrop);

  on("picker-ok", "click", acceptPick);
  on("picker-cancel", "click", () => finishPick(null));
  on("picker", "close", () => { if (picker.resolve) finishPick(null); });
  on("picker-up", "click", () => browse(picker.listing?.parent));
  on("picker-go", "click", () => browse($("picker-path").value));
  on("picker-hidden", "change", drawPicker);
  for (const [id, action] of [["picker-path", () => browse($("picker-path").value)], ["picker-name", acceptPick]]) {
    on(id, "keydown", (e) => {
      if (e.key === "Enter") { e.preventDefault(); action(); }
    });
  }

  on("confirm-yes", "click", () => $("confirm").close("yes"));
  on("confirm-no", "click", () => $("confirm").close("no"));

  // The recovery key window closes only after the person says it is saved.
  on("recovery", "cancel", (e) => e.preventDefault());
  on("recovery", "keydown", (e) => { if (e.key === "Escape") e.preventDefault(); });
  on("recovery", "close", () => { if ($("recovery-key").textContent) $("recovery").showModal(); });
  on("recovery-saved", "change", (e) => { $("recovery-done").disabled = !e.target.checked; });
  on("recovery-copy", "click", (e) => copy($("recovery-key").textContent, e.target));
  on("recovery-save", "click", () => download("MEE216-recovery-key.txt",
    `MEE216 recovery key\nCreated ${new Date().toLocaleString()}\n\n${$("recovery-key").textContent}\n\nKeep this private, and away from the locked files.\n`));
  on("recovery-print", "click", () => window.print());
  // While the recovery key is open, only its print sheet goes to the printer.
  let hiddenBefore = [];
  window.addEventListener("beforeprint", () => {
    if (!$("recovery").open) return;
    hiddenBefore = all("body > :not(script)").map((n) => [n, n.hidden]);
    hiddenBefore.forEach(([n]) => { n.hidden = n.id !== "print-sheet"; });
  });
  window.addEventListener("afterprint", () => {
    hiddenBefore.forEach(([n, was]) => { n.hidden = was; });
    hiddenBefore = [];
  });

  all('input[name="message-op"]').forEach((r) => r.addEventListener("change", updateMessageMode));
  on("message-form", "submit", runMessage);
  on("message-copy", "click", (e) => copy($("message-out").value, e.target));
  on("message-save", "click", () =>
    download(messageOp() === "lock" ? "locked-message.txt" : "message.txt", $("message-out").value));
  on("message-clear", "click", () => {
    for (const id of ["message-in", "message-out", "message-password", "message-confirm"]) $(id).value = "";
    $("message-result").hidden = true;
  });

  on("gen-kind", "change", () => { $("gen-length").value = $("gen-kind").value === "words" ? 6 : 20; });
  on("gen", "click", async () => {
    try {
      const made = await api("POST", "/api/genpass",
        { kind: $("gen-kind").value, length: Math.trunc(Number($("gen-length").value)) || 0 });
      $("gen-out").value = made.password;
      $("gen-note").textContent = `Strength: ${made.label}.`;
    } catch (error) {
      notice(error.message);
    }
  });
  on("gen-copy", "click", (e) => copy($("gen-out").value, e.target));
  on("selftest", "click", async () => {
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
  history.replaceState(null, "", location.pathname); // drop the code from history
  if (code) {
    state.token = (await api("POST", "/api/session", { code })).token;
    sessionStorage.setItem("mee216", state.token);
  } else {
    state.token = sessionStorage.getItem("mee216") || "";
  }
  state.info = await api("GET", "/api/state");
  return params.getAll("open");
}

async function start() {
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

  const view = toOpen.length && toOpen.every(isLockedName) ? "unlock" : "lock";
  state.view = view;
  showView(view);
  addItems(view, toOpen.map((path) => ({ name: baseName(path), path })));

  setInterval(async () => {
    if (!state.token || !$("gone").hidden) return;
    try { await api("POST", "/api/ping"); } catch (error) { showGone("MEE216 is not running", error.message); }
  }, 20000);
}

start();
