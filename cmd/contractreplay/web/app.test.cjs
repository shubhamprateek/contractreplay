"use strict";
const fs = require("node:fs");
const vm = require("node:vm");
const path = require("node:path");
const {test} = require("node:test");
const assert = require("node:assert/strict");

const script = fs.readFileSync(path.join(__dirname, "app.js"), "utf8");
class Element {
  constructor() {
    this.children = [];
    this.listeners = {};
    this.textContent = "";
    this.value = "";
  }
  set innerHTML(_) { throw new Error("Unsafe HTML rendering"); }
  addEventListener(type, handler) { this.listeners[type] = handler; }
  append(...children) { this.children.push(...children); }
  replaceChildren(...children) { this.children = children; }
  click() {}
}
function text(element) {
  return element.textContent + element.children.map(text).join("");
}
function setup(fetch) {
  const ids = {};
  const document = {
    getElementById: (id) => ids[id] ||= new Element(),
    createElement: () => new Element(),
    createTextNode: (value) => Object.assign(new Element(), {textContent: value}),
  };
  vm.runInNewContext(script, {document, fetch, TextDecoder, TextEncoder, Blob, URL, setTimeout});
  return (id) => document.getElementById(id);
}
const malicious = '<img src=x onerror="alert(1)">';
function sampleReport() {
  const result = (name, classification) => ({
    consumer: malicious, name, method:"GET", path:"/x", classification,
    before:{status:"pass",checks:[{side:"response",status:"pass",reason:"valid"}]},
    after:{status:"fail",checks:[{side:"response",status:"fail",path:"$/x",reason:malicious}]},
  });
  return {counts:{regression:1,"unchanged-pass":1},consumers:[{consumer:malicious,fixtures:2,regressions:1,indeterminate:0}],results:[result("break","regression"),result("ok","unchanged-pass")]};
}
test("raw JSON numbers reach the server; safe text rendering and filters", async () => {
  let request;
  const $ = setup(async (url, options) => {request = {url, ...options};return {ok:true,json:async()=>sampleReport()};});
  $("old").value = '{"value":9007199254740993,"dup":1,"dup":2}';
  $("new").value = "{}";
  $("fixtures").value = "[]";
  await $("comparison").listeners.submit({preventDefault(){}});
  assert.equal(request.url,"/api/compare");
  assert.match(request.body,/9007199254740993/);
  assert.match(request.body,/"dup":1,"dup":2/);
  assert.equal($("result").hidden,false);
  assert.equal($("details").children.length,2);
  assert.match(text($("details")),/onerror=/);
  $("filter").value="regression";
  $("filter").listeners.change();
  assert.equal($("details").children.length,1);
  $("old").listeners.input();
  assert.equal($("result").hidden,true);
});
test("oversized file/input rejected before read or request", async () => {
  const $ = setup(async()=>{throw new Error("must not request");});
  const file ={name:"large.json",size:1048577,arrayBuffer(){throw new Error("must not read");}};
  await $("old-file").listeners.change({target:{files:[file],value:"large.json"}});
  assert.match($("status").textContent,/exceeds 1 MiB/);
  $("old").value=" ".repeat(1048576)+"{}";$("new").value="{}";$("fixtures").value="[]";
  await $("comparison").listeners.submit({preventDefault(){}});
  assert.match($("status").textContent,/exceeds 1 MiB/);
});
test("file decode errors and server errors never show stale report", async () => {
  const $ = setup(async()=>({ok:false,json:async()=>({error:"server rejected malformed fixture"})}));
  const bytes = Uint8Array.of(255);
  await $("old-file").listeners.change({target:{files:[{name:"bad.json",size:1,arrayBuffer:async()=>bytes.buffer}]}});
  assert.match($("status").textContent,/Could not load file/);
  $("old").value="{}";$("new").value="{}";$("fixtures").value="[]";
  await $("comparison").listeners.submit({preventDefault(){}});
  assert.equal($("result").hidden,true);
  assert.match($("status").textContent,/server rejected/);
});
