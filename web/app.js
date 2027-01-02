"use strict";
const $ = (id) => document.getElementById(id);
let revision=0, active=null;
const analysisTimeout=10000;
const sample = [
  {id:"checkout",durationMs:3000,dependsOn:[]},
  {id:"lint",durationMs:12000,dependsOn:["checkout"]},
  {id:"build",durationMs:26000,dependsOn:["checkout"]},
  {id:"unit-tests",durationMs:17000,dependsOn:["build"]},
  {id:"integration-tests",durationMs:39000,dependsOn:["build"]},
  {id:"package",durationMs:8000,dependsOn:["unit-tests","integration-tests","lint"]}
];
function format(ms) {
  return ms >= 60000 ? (ms/60000).toFixed(1)+" min" : (ms/1000).toLocaleString(undefined,{maximumFractionDigits:3})+" s";
}
function node(tag,text,className){
  const e=document.createElement(tag);
  if(text!==undefined)e.textContent=text;
  if(className)e.className=className;
  return e;
}
function signedFinish(delta){
  return delta===0?"Same":format(Math.abs(delta))+(delta<0?" faster":" slower");
}
function renderSweep(result){
  const sweep=result.capacitySweep, rows=$("sweepRows");
  rows.replaceChildren();
  $("sweep").hidden=!sweep;
  if(!sweep)return;
  const fastest=sweep.points[sweep.fastestRunnerLimit-1];
  const first=sweep.firstCriticalPathRunnerLimit;
  $("sweepSummary").textContent="Fastest simulated finish among "+sweep.points.length+" tested counts: "+
    fastest.runnerLimit+" runner"+(fastest.runnerLimit===1?"":"s")+", "+format(fastest.makespanMs)+" (fewest runners on ties). "+
    (first===null?"No tested count reached the critical-path bound.":"First tested count reaching the critical-path bound: "+first+".");
  for(const point of sweep.points){
    const row=node("tr");
    const label=node("th",String(point.runnerLimit));
    label.setAttribute("scope","row");
    row.append(label,node("td",format(point.makespanMs)),node("td",format(point.lowerBoundMs)),
      node("td",signedFinish(point.finishDeltaMs)),node("td",(point.utilization*100).toFixed(1)+"%"));
    rows.append(row);
  }
}
// Reconcile bounded aggregate results before presenting capacity trade-offs.
function validateSweep(result,request){
  const sweep=result.capacitySweep, count=request.sweepMaxRunners;
  if(count===undefined){
    if(sweep!==undefined)throw new Error("Unexpected capacity sweep.");
    return;
  }
  if(!sweep||!Array.isArray(sweep.points)||sweep.points.length!==count||
     !Number.isSafeInteger(result.totalWorkMs)||result.totalWorkMs<=0||
     !Number.isSafeInteger(result.criticalPathMs)||result.criticalPathMs<=0||
     !Number.isSafeInteger(result.makespanMs)||result.makespanMs<=0||
     result.runnerLimit!==request.runnerLimit)throw new Error("Unexpected capacity sweep.");
  let fastest=0,best=Infinity,first=null;
  for(const [i,p] of sweep.points.entries()){
    const runners=i+1, expectedBound=Math.max(result.criticalPathMs,Math.ceil(result.totalWorkMs/runners));
    if(p?.runnerLimit!==runners||!Number.isSafeInteger(p.makespanMs)||p.makespanMs<expectedBound||
      p.makespanMs>result.totalWorkMs||p.lowerBoundMs!==expectedBound||p.finishDeltaMs!==p.makespanMs-result.makespanMs||
      !Number.isFinite(p.utilization)||p.utilization<=0||p.utilization>1||
      Math.abs(p.utilization-result.totalWorkMs/(p.makespanMs*runners))>1e-12||
      (runners===result.runnerLimit&&p.makespanMs!==result.makespanMs)||
      (runners===result.comparison?.runnerLimit&&p.makespanMs!==result.comparison.makespanMs))
      throw new Error("Inconsistent capacity sweep.");
    if(p.makespanMs<best){fastest=runners;best=p.makespanMs;}
    if(first===null&&p.makespanMs===result.criticalPathMs)first=runners;
  }
  if(sweep.fastestRunnerLimit!==fastest||sweep.firstCriticalPathRunnerLimit!==first)
    throw new Error("Inconsistent capacity sweep summary.");
}
function render(result) {
  $("metrics").replaceChildren();
  for(const [label,value] of [["Critical path",result.criticalPathMs],["Simulated finish",result.makespanMs],["Theoretical lower bound",result.lowerBoundMs],["Total job work",result.totalWorkMs]]){
    const card=node("div",undefined,"metric");
    card.append(node("strong",format(value)),node("span",label));
    $("metrics").append(card);
  }
  $("path").textContent=result.criticalPath.join(" → ");
  renderSchedule(result,"slots","timeline");
  const comparison=result.comparison;
  $("comparison").hidden=!comparison;
  $("comparisonRows").replaceChildren();
  $("candidateSlots").replaceChildren();
  $("candidateTimeline").replaceChildren();
  if(comparison){
    $("baselineLabel").textContent="Baseline ("+result.runnerLimit+")";
    $("candidateLabel").textContent="Candidate ("+comparison.runnerLimit+")";
    const pct=n=>(n*100).toFixed(1)+"%";
    for(const [label,baseline,candidate] of [
      ["Simulated finish",format(result.makespanMs),format(comparison.makespanMs)],
      ["Theoretical lower bound",format(result.lowerBoundMs),format(comparison.lowerBoundMs)],
      ["Configured capacity used",pct(comparison.baselineUtilization),pct(comparison.utilization)]
    ]){
      const row=node("tr");row.append(node("th",label),node("td",baseline),node("td",candidate));$("comparisonRows").append(row);
    }
    const delta=comparison.finishDeltaMs;
    $("comparisonSummary").textContent=delta===0?"Same simulated finish.":format(Math.abs(delta))+(delta<0?" faster":" slower")+" with the candidate runner count.";
    renderSchedule(comparison,"candidateSlots","candidateTimeline");
  }
  renderSweep(result);
  $("results").hidden=false;
}
function renderSchedule(result,slotsID,timelineID) {
  $(slotsID).replaceChildren();
  $(timelineID).replaceChildren();
  const lanes=new Map();
  for(const slot of result.slots){
    if(!lanes.has(slot.runner))lanes.set(slot.runner,[]);
    lanes.get(slot.runner).push(slot);
    const row=node("tr");
    for(const v of [slot.id,String(slot.runner),format(slot.startMs),format(slot.endMs)])row.append(node("td",v));
    $(slotsID).append(row);
  }
  for(const [runner,slots] of [...lanes].sort((a,b)=>a[0]-b[0])){
    const lane=node("div",undefined,"lane"), track=node("div",undefined,"track");
    track.setAttribute("aria-hidden","true");
    let cursor=0;
    for(const slot of slots){
      // Flex grow represents elapsed time; values are numeric durations.
      if(slot.startMs>cursor){const gap=node("div");gap.style.flexGrow=slot.startMs-cursor;gap.style.flexBasis="0";track.append(gap);}
      const bar=node("div",undefined,"bar");
      bar.style.flexGrow=slot.endMs-slot.startMs;bar.style.flexBasis="0";
      bar.title=slot.id;
      track.append(bar);cursor=slot.endMs;
    }
    if(cursor<result.makespanMs){const gap=node("div");gap.style.flexGrow=result.makespanMs-cursor;gap.style.flexBasis="0";track.append(gap);}
    lane.append(node("span","Runner "+runner),track);$(timelineID).append(lane);
  }
}
function setBusy(busy){
  $("analyze").disabled=busy;
  $("demo").disabled=busy;
  $("cancel").disabled=!busy;
}
function cancelAnalysis(message){
  revision++;
  const previous=active;
  active=null;
  if(previous){
    clearTimeout(previous.timer);
    previous.controller.abort();
  }
  setBusy(false);
  $("results").hidden=true;
  $("status").textContent=message;
}
function loadSample(){
  cancelAnalysis("");
  $("jobs").value=JSON.stringify(sample,null,2);
  $("runners").value="2";
  $("comparisonRunners").value="";
  $("sweepMax").value="";
}
async function analyze(){
  if($("analyze").disabled)return;
  const started=++revision;
  const controller=new AbortController();
  const run={controller,timer:undefined};
  active=run;
  setBusy(true);
  $("results").hidden=true;
  $("status").textContent="Analyzing…";
  try{
    const jobs=JSON.parse($("jobs").value);
    const runnerLimit=Number($("runners").value);
    if(!Number.isInteger(runnerLimit)||runnerLimit<1||runnerLimit>100)throw new Error("Enter a runner count from 1 to 100.");
    const request={jobs,runnerLimit};
    const candidate=$("comparisonRunners").value.trim();
    if(candidate!==""){
      const count=Number(candidate);
      if(!Number.isInteger(count)||count<1||count>100)throw new Error("Enter a candidate runner count from 1 to 100.");
      request.comparisonRunnerLimit=count;
    }
    const sweep=$("sweepMax").value.trim();
    if(sweep!==""){
      const count=Number(sweep);
      if(!Number.isInteger(count)||count<1||count>20)throw new Error("Enter a sweep maximum from 1 to 20.");
      request.sweepMaxRunners=count;
    }
    run.timer=setTimeout(()=>controller.abort(new Error("Analysis timed out. Try again.")),analysisTimeout);
    const response=await fetch("api/analyze",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify(request),signal:controller.signal});
    const body=await response.json();
    if(started!==revision)return;
    if(controller.signal.aborted)throw controller.signal.reason;
    if(!response.ok)throw new Error(body.error||"Analysis failed");
    validateSweep(body,request);
    render(body);
    $("status").textContent="Simulation complete. Compare runner counts to explore trade-offs.";
  }catch(e){
    if(started===revision)$("status").textContent=controller.signal.aborted
      ?controller.signal.reason?.message||"Analysis canceled."
      :e.message||"Analysis failed.";
  }finally{
    clearTimeout(run.timer);
    if(active===run){active=null;setBusy(false);}
  }
}
for(const id of ["jobs","runners","comparisonRunners","sweepMax"]){
  $(id).addEventListener("input",()=>cancelAnalysis("Inputs changed. Analyze again."));
}
$("demo").addEventListener("click",loadSample);
$("cancel").addEventListener("click",()=>{if(active)cancelAnalysis("Analysis canceled. Analyze again when ready.");});
$("analyze").addEventListener("click",analyze);
loadSample();
