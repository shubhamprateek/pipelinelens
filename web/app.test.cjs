const {test} = require("node:test");
const assert = require("node:assert/strict");
const vm = require("node:vm");
const fs = require("node:fs");

function setup(response, timers={setTimeout,clearTimeout}) {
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
  const context={document,AbortController,...timers,fetch:async(url,opts)=>{calls.push({url,opts});return typeof response==="function"?response(opts):response;}};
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

function sweepResponse(){
  return {runnerLimit:2,criticalPathMs:10,makespanMs:10,lowerBoundMs:10,totalWorkMs:15,criticalPath:["a"],slots:[],
    capacitySweep:{points:[
      {runnerLimit:1,makespanMs:15,lowerBoundMs:15,finishDeltaMs:5,utilization:1},
      {runnerLimit:2,makespanMs:10,lowerBoundMs:10,finishDeltaMs:0,utilization:.75},
      {runnerLimit:3,makespanMs:10,lowerBoundMs:10,finishDeltaMs:0,utilization:.5}
    ],fastestRunnerLimit:2,firstCriticalPathRunnerLimit:2}}
}
test("opt-in sweep renders all tested counts and chooses smallest fastest count",async()=>{
  const ui=setup({ok:true,json:async()=>sweepResponse()});
  ui.get("sweepMax").value="3";
  await ui.get("analyze").handlers.click();
  assert.equal(JSON.parse(ui.calls[0].opts.body).sweepMaxRunners,3);
  assert.equal(ui.get("sweep").hidden,false);
  assert.equal(ui.get("sweepRows").children.length,3);
  assert.match(ui.get("sweepSummary").textContent,/2 runners.*fewest runners on ties.*bound: 2/);
  assert.equal(ui.get("sweepRows").children[0].children[4].textContent,"100.0%");
  ui.get("demo").handlers.click();
  assert.equal(ui.get("sweepMax").value,"");
});
test("invalid sweep means no request; inconsistent response means no displayed report",async()=>{
  const invalid=setup(null);
  invalid.get("sweepMax").value="21";
  await invalid.get("analyze").handlers.click();
  assert.equal(invalid.calls.length,0);
  assert.match(invalid.get("status").textContent,/sweep maximum/);
  for(const corrupt of [
    x=>x.capacitySweep.points.pop(),x=>x.capacitySweep.fastestRunnerLimit=3,
    x=>x.capacitySweep.firstCriticalPathRunnerLimit=null,
    x=>x.capacitySweep.points[1].finishDeltaMs=1,
    x=>x.capacitySweep.points[0].utilization=.9
  ]){
    const ui=setup({ok:true,json:async()=>{const x=sweepResponse();corrupt(x);return x}});
    ui.get("sweepMax").value="3";
    await ui.get("analyze").handlers.click();
    assert.equal(ui.get("results").hidden,true);
    assert.match(ui.get("status").textContent,/capacity sweep/);
  }
});

test("changed sweep input suppresses a pending result and requires reanalysis",async()=>{
  let resolve;
  const ui=setup(()=>new Promise(r=>{resolve=r}));
  ui.get("sweepMax").value="3";
  const pending=ui.get("analyze").handlers.click();
  ui.get("sweepMax").value="4";
  ui.get("sweepMax").handlers.input();
  resolve({ok:true,json:async()=>sweepResponse()});
  await pending;
  assert.equal(ui.get("results").hidden,true);
  assert.equal(ui.get("status").textContent,"Inputs changed. Analyze again.");
  assert.equal(ui.get("analyze").disabled,false);
});

test("cancel and replacement abort old signals and stale finally cannot unlock new controls",async()=>{
  const resolvers=[];
  const ui=setup(()=>new Promise(resolve=>resolvers.push(resolve)));
  const first=ui.get("analyze").handlers.click();
  assert.equal(ui.get("cancel").disabled,false);
  ui.get("cancel").handlers.click();
  assert.equal(ui.calls[0].opts.signal.aborted,true);
  assert.equal(ui.get("analyze").disabled,false);
  assert.equal(ui.get("cancel").disabled,true);
  assert.match(ui.get("status").textContent,/canceled/);
  ui.get("sweepMax").value="3";
  const second=ui.get("analyze").handlers.click();
  resolvers[0]({ok:true,json:async()=>sweepResponse()});
  await first;
  assert.equal(ui.get("results").hidden,true);
  assert.equal(ui.get("analyze").disabled,true);
  assert.equal(ui.get("cancel").disabled,false);
  assert.equal(ui.calls[1].opts.signal.aborted,false);
  resolvers[1]({ok:true,json:async()=>sweepResponse()});
  await second;
  assert.equal(ui.get("results").hidden,false);
  assert.equal(ui.get("analyze").disabled,false);
  assert.equal(ui.get("cancel").disabled,true);
});

test("editing an input aborts the active request and allows a new analysis",async()=>{
  let resolve;
  const ui=setup(()=>new Promise(r=>{resolve=r}));
  const pending=ui.get("analyze").handlers.click();
  ui.get("runners").value="4";
  ui.get("runners").handlers.input();
  assert.equal(ui.calls[0].opts.signal.aborted,true);
  assert.equal(ui.get("analyze").disabled,false);
  assert.equal(ui.get("cancel").disabled,true);
  resolve({ok:false,json:async()=>({error:"stale error"})});
  await pending;
  assert.equal(ui.get("status").textContent,"Inputs changed. Analyze again.");
});

test("a stalled response body aborts at the ten-second deadline and permits another analysis",async()=>{
  let fire,cleared=false,calls=0;
  const timers={setTimeout(fn,ms){assert.equal(ms,10000);fire=fn;return 1},clearTimeout(id){if(id===1)cleared=true}};
  let bodyEntered;
  const entered=new Promise(resolve=>{bodyEntered=resolve});
  const ui=setup(opts=>{
    calls++;
    if(calls===2)return {ok:true,json:async()=>sweepResponse()};
    return {ok:true,json:()=>new Promise((_,reject)=>{
      opts.signal.addEventListener("abort",()=>reject(opts.signal.reason),{once:true});
      bodyEntered();
    })};
  },timers);
  ui.get("sweepMax").value="3";
  const pending=ui.get("analyze").handlers.click();
  await entered;fire();await pending;
  assert.equal(ui.calls[0].opts.signal.aborted,true);
  assert.match(ui.get("status").textContent,/timed out/);
  assert.equal(ui.get("results").hidden,true);
  assert.equal(ui.get("analyze").disabled,false);
  assert.equal(cleared,true);
  await ui.get("analyze").handlers.click();
  assert.equal(ui.get("results").hidden,false);
  assert.equal(ui.get("cancel").disabled,true);
});
