const {test} = require("node:test");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const fs = require("node:fs");

function setup(response) {
  class Element {
    constructor(tag){this.tag=tag;this.children=[];this.style={};this.value="";this.textContent="";this.hidden=false;this.disabled=false;this.handlers={};}
    append(...nodes){this.children.push(...nodes);}
    replaceChildren(...nodes){this.children=nodes;}
    setAttribute(key,value){this[key]=value;}
    addEventListener(key,fn){this.handlers[key]=fn;}
  }
  const ids=new Map();
  const calls=[];
  const document={getElementById(id){if(!ids.has(id))ids.set(id,new Element(id));return ids.get(id);},createElement(tag){return new Element(tag);}};
  const context={document,AbortSignal,fetch:async(url,opts)=>{calls.push({url,opts});return response;}};
  vm.runInNewContext(fs.readFileSync(__dirname+"/app.js","utf8"),context);
  return {get:document.getElementById,calls};
}

test("sample loads and renders exact response without markup insertion",async()=>{
  const ui=setup({ok:true,json:async()=>({criticalPathMs:50,makespanMs:60,lowerBoundMs:50,totalWorkMS:80,totalWorkMs:80,criticalPath:["a","b"],slots:[{id:"<script>",runner:1,startMs:0,endMs:25},{id:"b",runner:1,startMs:30,endMs:60}]})});
  assert.equal(JSON.parse(ui.get("jobs").value).length,6);
  await ui.get("analyze").handlers.click();
  assert.equal(ui.calls.length,1);
  assert.equal(JSON.parse(ui.calls[0].opts.body).runnerLimit,2);
  assert.equal(ui.get("results").hidden,false);
  assert.equal(ui.get("metrics").children.length,4);
  assert.equal(ui.get("slots").children[0].children[0].textContent,"<script>");
  assert.equal(ui.get("timeline").children[0].children[1].children.length,3);
  assert.equal(ui.get("analyze").disabled,false);
});

test("server validation errors hide results and restore controls",async()=>{
  const ui=setup({ok:false,json:async()=>({error:"dependencies contain a cycle"})});
  await ui.get("analyze").handlers.click();
  assert.equal(ui.get("results").hidden,true);
  assert.equal(ui.get("status").textContent,"dependencies contain a cycle");
  assert.equal(ui.get("demo").disabled,false);
});
test("invalid runner count and malformed JSON do not make calls",async()=>{
  const ui=setup(null);
  ui.get("runners").value="0";
  await ui.get("analyze").handlers.click();
  assert.equal(ui.calls.length,0);
  ui.get("demo").handlers.click();
  ui.get("jobs").value="{";
  await ui.get("analyze").handlers.click();
  assert.equal(ui.calls.length,0);
  assert.equal(ui.get("results").hidden,true);
});

test("capacity comparison shows signed difference, utilization and candidate schedule",async()=>{
  const ui=setup({ok:true,json:async()=>({
    runnerLimit:2,criticalPathMs:1000,makespanMs:3000,lowerBoundMs:2000,totalWorkMs:4000,
    criticalPath:["a"],slots:[{id:"a",runner:1,startMs:0,endMs:1000}],
    comparison:{runnerLimit:4,makespanMs:2000,lowerBoundMs:1000,finishDeltaMs:-1000,
      baselineUtilization:2/3,utilization:0.5,slots:[{id:"a",runner:1,startMs:0,endMs:1000}]}
  })});
  ui.get("comparisonRunners").value="4";
  await ui.get("analyze").handlers.click();
  assert.equal(JSON.parse(ui.calls[0].opts.body).comparisonRunnerLimit,4);
  assert.equal(ui.get("comparison").hidden,false);
  assert.equal(ui.get("comparisonSummary").textContent,"1 s faster with the candidate runner count.");
  assert.equal(ui.get("comparisonRows").children[2].children[1].textContent,"66.7%");
  assert.equal(ui.get("comparisonRows").children[2].children[2].textContent,"50.0%");
  assert.equal(ui.get("candidateSlots").children.length,1);
  ui.get("demo").handlers.click();
  assert.equal(ui.get("comparisonRunners").value,"");
  assert.equal(ui.get("results").hidden,true);
});
test("invalid candidate count is rejected before fetch",async()=>{
  const ui=setup(null);
  ui.get("comparisonRunners").value="101";
  await ui.get("analyze").handlers.click();
  assert.equal(ui.calls.length,0);
  assert.match(ui.get("status").textContent,/candidate runner count/);
});
