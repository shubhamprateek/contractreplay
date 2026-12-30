"use strict";
const $ = (id) => document.getElementById(id);
const labels = {
  regression: "New regressions", "unchanged-pass": "Passing both", fixed: "Fixed",
  "existing-failure": "Existing failures", indeterminate: "Indeterminate",
};
const editors = ["old", "new", "fixtures"];
let report = null;
let generation = 0;
let busy = false;

function node(tag, content, className) {
  const element = document.createElement(tag);
  if (content !== undefined) element.textContent = content;
  if (className) element.className = className;
  return element;
}
function setStatus(message, error = false) {
  $("status").textContent = message;
  $("status").className = error ? "error" : "";
}
function setBusy(value) {
  busy = value;
  $("run").disabled = value;
  $("demo").disabled = value;
  for (const name of editors) {
    $(name).disabled = value;
    $(name + "-file").disabled = value;
  }
}
function changed() {
  generation++;
  report = null;
  $("result").hidden = true;
  setStatus("");
}
for (const name of editors) {
  const editor = $(name);
  editor.addEventListener("input", changed);
  $(name + "-file").addEventListener("change", async (event) => {
    const file = event.target.files[0];
    if (!file || busy) return;
    const current = ++generation;
    setBusy(true);
    try {
      if (file.size > 1048576) throw new Error("File exceeds 1 MiB");
      // Fatal UTF-8 decoding preserves the server's strict input guarantees.
      const content = new TextDecoder("utf-8", {fatal: true}).decode(await file.arrayBuffer());
      if (current !== generation) return;
      editor.value = content;
      changed();
      setStatus("Loaded " + file.name);
    } catch (error) {
      if (current === generation) setStatus("Could not load file: " + error.message, true);
    } finally {event.target.value = ""; setBusy(false);}
  });
}
$("demo").addEventListener("click", async () => {
  if (busy) return;
  setBusy(true);
  try {
    const response = await fetch("/demo.json");
    if (!response.ok) throw new Error("Demo unavailable");
    const input = await response.json();
    for (const name of editors) $(name).value = JSON.stringify(input[name], null, 2);
    changed();
    setStatus("Sample loaded. Compare to see regressions across mobile and reporting fixtures.");
  } catch (error) {setStatus(error.message, true);}
  finally {setBusy(false);}
});
$("comparison").addEventListener("submit", async (event) => {
  event.preventDefault();
  if (busy) return;
  changed();
  if (editors.some(name => !$(name).value.trim())) {
    setStatus("Supply both contracts and a fixture array first.", true);return;
  }
  // Send the raw edits without parsing/re-serializing in JavaScript. In
  // particular, large numeric literals and duplicate keys must reach the
  // server unchanged: JS would round or collapse them.
  const body = '{"old":' + $("old").value + ',"new":' + $("new").value + ',"fixtures":' + $("fixtures").value + '}';
  if (new TextEncoder().encode(body).length > 1048576) {
    setStatus("Combined JSON input exceeds 1 MiB.", true);return;
  }
  setBusy(true);
  setStatus("Comparing fixtures…");
  try {
    const response = await fetch("/api/compare", {
      method: "POST", headers: {"Content-Type": "application/json"}, body,
    });
    const data = await response.json();
    if (!response.ok) throw new Error(data.error || "Comparison failed");
    if (!data || !Array.isArray(data.results) || !Array.isArray(data.consumers) || !data.counts) throw new Error("Invalid server report");
    report = data;
    $("filter").value = "all";
    renderReport(data);
    $("result").hidden = false;
    setStatus("Compared " + data.results.length + " fixtures.");
  } catch (error) {
    report = null;
    $("result").hidden = true;
    setStatus(error.message || "Comparison failed", true);
  } finally {setBusy(false);}
});
function renderReport(data) {
  const summary = Object.keys(labels).map((kind) => {
    const panel = node("div", undefined, "metric");
    panel.append(node("strong", data.counts[kind] || 0, kind), node("span", labels[kind]));
    return panel;
  });
  $("summary").replaceChildren(...summary);
  $("consumers").replaceChildren(...data.consumers.map((c) => {
    const panel = node("div", undefined, "consumer");
    panel.append(node("strong", c.consumer), node("p", c.fixtures + " fixtures"), node("span", c.regressions + " new regressions", c.regressions ? "regression" : "pass"), node("p", c.indeterminate + " indeterminate"));
    return panel;
  }));
  renderDetails();
}
function renderDetails() {
  if (!report) return;
  const filter = $("filter").value;
  const rows = report.results.filter(row => filter === "all" || row.classification === filter);
  $("details").replaceChildren(...rows.map(renderFixture));
  if (rows.length === 0) $("details").append(node("p", "No fixtures match this filter."));
}
function renderFixture(fixture) {
  const details = node("details", undefined, "fixture");
  details.open = fixture.classification === "regression" || fixture.classification === "indeterminate";
  const title = node("summary", fixture.consumer + " · " + fixture.name);
  title.append(node("span", labels[fixture.classification], "badge " + fixture.classification));
  details.append(title, node("p", fixture.method + " " + fixture.path, "operation"));
  const checks = node("div", undefined, "checks");
  for (const [name, observation] of [["Baseline", fixture.before], ["Candidate", fixture.after]]) {
    const column = node("section", undefined, "check-column");
    const heading = node("h4", name + " · " + observation.status, observation.status);
    column.append(heading);
    for (const check of observation.checks) {
      const text = node("p");
      text.append(node("strong", check.side + ": " + check.status, check.status));
      text.append(document.createTextNode(" — " + check.reason));
      if (check.path) text.append(document.createTextNode(" at "), node("code", check.path));
      column.append(text);
    }
    checks.append(column);
  }
  details.append(checks);
  return details;
}
$("filter").addEventListener("change", renderDetails);
$("export").addEventListener("click", () => {
  if (!report) return;
  const blob = new Blob([JSON.stringify(report, null, 2) + "\n"], {type:"application/json"});
  const url = URL.createObjectURL(blob);
  const link = document.createElement("a");
  link.href = url;
  link.download = "contract-replay-report.json";
  link.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
});
