"use strict";
const $ = (id) => document.getElementById(id);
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
function render(result) {
  $("metrics").replaceChildren();
  for(const [label,value] of [["Critical path",result.criticalPathMs],["Simulated finish",result.makespanMs],["Theoretical lower bound",result.lowerBoundMs],["Total job work",result.totalWorkMs]]){
    const card=node("div",undefined,"metric");
    card.append(node("strong",format(value)),node("span",label));
    $("metrics").append(card);
  }
  $("path").textContent=result.criticalPath.join(" → ");
  $("slots").replaceChildren();
  $("timeline").replaceChildren();
  const lanes=new Map();
  for(const slot of result.slots){
    if(!lanes.has(slot.runner))lanes.set(slot.runner,[]);
    lanes.get(slot.runner).push(slot);
    const row=node("tr");
    for(const v of [slot.id,String(slot.runner),format(slot.startMs),format(slot.endMs)])row.append(node("td",v));
    $("slots").append(row);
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
    lane.append(node("span","Runner "+runner),track);$("timeline").append(lane);
  }
  $("results").hidden=false;
}
function loadSample(){
  $("jobs").value=JSON.stringify(sample,null,2);
  $("runners").value="2";
  $("results").hidden=true;
  $("status").textContent="";
}
async function analyze(){
  $("analyze").disabled=true;
  $("demo").disabled=true;
  $("results").hidden=true;
  $("status").textContent="Analyzing…";
  try{
    const jobs=JSON.parse($("jobs").value);
    const runnerLimit=Number($("runners").value);
    if(!Number.isInteger(runnerLimit)||runnerLimit<1||runnerLimit>100)throw new Error("Enter a runner count from 1 to 100.");
    const response=await fetch("api/analyze",{method:"POST",headers:{"Content-Type":"application/json"},body:JSON.stringify({jobs,runnerLimit}),signal:AbortSignal.timeout(10000)});
    const body=await response.json();
    if(!response.ok)throw new Error(body.error||"Analysis failed");
    render(body);
    $("status").textContent="Simulation complete. Compare runner counts to explore trade-offs.";
  }catch(e){$("status").textContent=e.message||"Analysis failed.";}
  finally{$("analyze").disabled=false;$("demo").disabled=false;}
}
$("demo").addEventListener("click",loadSample);
$("analyze").addEventListener("click",analyze);
loadSample();
