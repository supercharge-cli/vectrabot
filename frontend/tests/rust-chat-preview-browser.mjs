import { createServer } from "node:http";
import { spawn } from "node:child_process";
import { once } from "node:events";
import { mkdtemp, readFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join, resolve, sep, extname } from "node:path";
import assert from "node:assert/strict";

const root=resolve(process.argv[2]);
const dir=await mkdtemp(join(tmpdir(),"vectra-preview-test-"));
const testScript=`<script type="module">
// Drive the same event callback used by the desktop client.
let stream;
window.EventSource = class { constructor(){stream=this;} close(){} };
const waitFor = async (get) => { for (let i=0;i<80;i++) { const value=get(); if (value) return value; await new Promise(r=>setTimeout(r,60)); } throw Error("timed out"); };
try {
  await waitFor(()=>window.__openWorkspace);
  await window.__openWorkspace({id:"fixture",name:"Local test"});
  await waitFor(()=>stream?.onmessage && document.querySelector("#working"));
  const frame=(kind, body)=>stream.onmessage({data:JSON.stringify({kind,botId:"fixture",threadId:"trial",...body})});
  const working=()=>!document.querySelector("#working").hidden;
  frame("turn",{busy:false});
  frame("session",{session:{busy:false,job:{state:"running"}}});
  if(!working() || !document.querySelector("#chat-stop").hidden) throw Error("job start must show activity without blocking chat");
  frame("session",{session:{busy:false,job:{state:"running",canSteer:true,activity:"Terminal command — completed"}}});
  if(!document.querySelector("#working-text").title.includes("Terminal command — completed")) throw Error("missing live activity");
  const redirect=document.querySelector("#redirect-job");
  if(redirect.hidden) throw Error("missing redirect");
  redirect.click();
  if(document.querySelector("#chat-prompt").value!=="/steer ") throw Error("redirect prefix");
  document.querySelector("#chat-prompt").value="";
  const logStep=(jobLog)=>frame("message",{message:{id:"ack",role:"bot",kind:"text",text:"Working",jobLog,at:Date.now()}});
  logStep(["Job started"]);
  document.querySelector(".job-history summary").click();
  logStep(["Job started","File edit — completed"]);
  if(!document.querySelector(".job-history[open]")?.textContent.includes("File edit")) throw Error("history lost during update");
  frame("message",{message:{id:"report",role:"bot",kind:"text",text:"Finished\\n\\nVECTRA_DISPATCH_SUPERCHARGE_V1",at:Date.now()}});
  frame("session",{session:{busy:false}});
  if(document.querySelector("#chat-log").textContent.includes("VECTRA_DISPATCH")) throw Error("control marker exposed");
  if(working()) throw Error("job finished but activity stayed visible");
  const ask=(state,answer)=>frame("message",{message:{id:"question",role:"bot",kind:"request",at:Date.now(),
    request:{id:"q1",type:"question",state,answer,questions:[
      {question:"Repo?",options:[{label:"GitHub URL"},{label:"Upload"}]},
      {question:"Priority?",options:[{label:"Speed"}]}
    ]}}});
  ask("pending");
  if(document.querySelectorAll("#m-question .opt").length!==3) throw Error("missing choices");
  ask("answered",{outcome:"accepted",answers:{"Priority?":["ui/ux design"],"Repo?":["GitHub URL"]}});
  const summary=document.querySelector("#m-question");
  if(summary.querySelector("button,input") || summary.textContent.includes("Upload")) throw Error("stale answer form");
  const pairs=Array.from(summary.querySelectorAll("dt,dd"),n=>n.textContent);
  if(pairs.join("|")!=="Repo?|GitHub URL|Priority?|ui/ux design") throw Error("incorrect answer pairing");
  frame("message",{message:{id:"desk",role:"bot",kind:"request",at:Date.now(),request:{id:"desk",type:"question",state:"pending",questions:[{question:"Desktop handoff: Check the screen"}]}}});
  if(!document.querySelector("#m-desk .action-card").textContent.includes("Take over")) throw Error("missing handoff");
  frame("message",{message:{id:"routine",role:"bot",kind:"routine_draft",at:Date.now(),text:JSON.stringify({name:"Check",prompt:"Check status",schedule:{type:"daily",time:"09:15"}})}});
  document.querySelector("#m-routine button").click();
  if(document.querySelector("#rt-time").value!=="09:15" || !document.querySelector("#rt-delete").hidden) throw Error("wrong schedule draft");
  document.querySelector("#routine-dialog").close();
  const draft=document.querySelector("#chat-prompt");
  draft.value="Consult @";
  draft.dispatchEvent(new Event("input"));
  await waitFor(()=>document.querySelectorAll("#palette button").length===3);
  // Each row shows the agent's colour dot and its name, with the kind on the right.
  const rows=[...document.querySelectorAll("#palette button")];
  if(!rows.every(r=>r.querySelector(".mention-dot"))) throw Error("mention rows need a colour dot");
  if(!rows.every(r=>r.querySelector(".desc"))) throw Error("mention rows need a kind label");
  if(rows.some(r=>r.textContent.includes("{"))) throw Error("mention rows must not show braces");
  draft.value="Consult @rev";
  draft.dispatchEvent(new Event("input"));
  if(document.querySelectorAll("#palette button").length!==1) throw Error("mention filtering");
  draft.dispatchEvent(new KeyboardEvent("keydown",{key:"Enter",bubbles:true,cancelable:true}));
  // The composer gets the bare tag, not a braced one.
  if(draft.value!=="Consult @Code Review ") throw Error("mention insertion: "+draft.value);
  draft.value="";
  draft.dispatchEvent(new Event("input"));
  const launcher=await waitFor(()=>Array.from(document.querySelectorAll("#composer-foot button")).find(b=>b.textContent==="Rust preview"));
  launcher.click();
  const dialog=document.querySelector("dialog[open]");
  if(!dialog) throw Error("dialog did not open");
  dialog.querySelector("textarea").value="browser fixture";
  dialog.querySelector("form").requestSubmit();
  await waitFor(()=>dialog.querySelector("pre").textContent==="Verified <em>literal</em>");
  if(dialog.querySelector("pre em")) throw Error("reply was interpreted as HTML");
  const vendor = () => performance.getEntriesByType("resource").map(e=>new URL(e.name).pathname).filter(p=>p.startsWith("/vendor/")).sort();
  const expect = (actual, expected) => { if (JSON.stringify(actual)!==JSON.stringify(expected)) throw Error("unexpected tool assets: " + actual); };
  expect(vendor(), []);
  dialog.close();
  document.querySelector('[data-tab="terminal"]').click();
  await waitFor(()=>document.querySelector("#term .xterm"));
  const terminal = ["/vendor/xterm/addon-fit.js","/vendor/xterm/xterm.css","/vendor/xterm/xterm.js"];
  expect(vendor(), terminal);
  document.querySelector('[data-tab="desktop"]').click();
  expect(vendor(), terminal);
  document.querySelector('[data-tab="chat"]').click();
  [...document.querySelectorAll("#m-desk button")].find(b=>b.textContent==="Take over").click();
  await waitFor(()=>document.getElementById("vnc").dataset.fixtureConnected);
  expect(vendor(), ["/vendor/novnc/rfb-bundle.js", ...terminal]);
  document.querySelector("#return-control").click();
  await waitFor(()=>!document.querySelector("#chat").hidden);
  document.documentElement.dataset.rustPreviewBrowser="passed";
} catch (e) {document.documentElement.dataset.rustPreviewBrowser=e.message;}
</script>`;
let calls=0, redirect=0, released=false, resumed=0;
const mime={".js":"text/javascript",".mjs":"text/javascript",".css":"text/css",".html":"text/html",".svg":"image/svg+xml"};
const server=createServer(async(req,res)=>{
 try {
  const base=`http://127.0.0.1:${server.address().port}`;
  const route=new URL(req.url,base).pathname;
  const json=(body,status=200)=>{res.writeHead(status,{"content-type":"application/json"});res.end(JSON.stringify(body));};
  if(route==="/api/instances/fixture/attach") return json({url:base, token:"fixture-credential-only"});
  if(route==="/api/bots") return json({bots:[{id:"fixture",name:"Fixture",main:true,threadId:"trial",tasks:[{threadId:"trial",title:"Local preview"}]}]});
  if(route==="/api/mentions") return json({items:["Code Review","Daily check","GitHub"].map((name,i)=>({id:String(i),kind:["Bot","Routine","Plugin"][i],name,label:"@"+name}))});
  if(route==="/api/events") return res.writeHead(204).end();
  if(route.endsWith("/computer/handoff") || route==="/api/threads/trial/respond") {
    let body="";
    for await (const chunk of req) body+=chunk;
    const data=JSON.parse(body);
    if(route.endsWith("/respond")) {
      assert.equal(released,true);
      assert.deepEqual(data,{requestId:"desk",answer:{outcome:"accepted",answers:{"Desktop handoff: Check the screen":["Done"]}}});
      resumed++;
      return json({ok:true});
    }
    released = data.action==="stop";
    return json({ok:true,handoff:!released});
  }
  if(route.endsWith("/computer/vnc-ticket")) return json({wsUrl:base.replace("http:","ws:")+"/fixture"});

  if(route==="/v1/chat/experimental") {
   let body="";
   for await(const chunk of req) body+=chunk;
   assert.equal(req.method,"POST");
   assert.equal(req.headers.authorization,"Bearer fixture-credential-only");
   assert.deepEqual(JSON.parse(body),{agent:"default",thread:"trial",message:"browser fixture"});
   calls++;
   return json({text:"Verified <em>literal</em>"});
  }
  if(route.startsWith("/api/bots/")&&req.method==="POST") redirect++;
  if(route.startsWith("/api/")||route.startsWith("/v1/")) return json({messages:[],routines:[],files:[],models:[],open:true});
  const file=resolve(root, route==="/"?"index.html":"."+route);
  if(!file.startsWith(root+sep)) return res.writeHead(404).end();
  const raw=await readFile(file);
  res.writeHead(200,{"content-type":mime[extname(file)]||"application/octet-stream"});
  const fixtureRfb = ';globalThis.NovncRFB = class extends EventTarget { constructor(el) { super(); el.dataset.fixtureConnected = "yes"; } focus() {} disconnect() {} };';
  res.end(route==="/"?raw.toString().replace("</body>",testScript+"</body>"):route==="/vendor/novnc/rfb-bundle.js"?Buffer.concat([raw,Buffer.from(fixtureRfb)]):raw);
 } catch(e) {res.writeHead(500).end(String(e));}
});
await new Promise(r=>server.listen(0,"127.0.0.1",r));
let chrome;
try {
 const origin=`http://127.0.0.1:${server.address().port}`;
 chrome=spawn("google-chrome",["--headless=new","--disable-background-networking","--no-first-run",
  "--no-default-browser-check","--disable-sync","--disable-gpu","--window-size=1300,900",
  "--user-data-dir="+dir,"--virtual-time-budget=9000","--dump-dom",origin+"/?rustChat=1&cloud="+encodeURIComponent(origin)]);
 const stdout=[];const stderr=[];
 chrome.stdout.on("data",c=>stdout.push(c));chrome.stderr.on("data",c=>stderr.push(c));
 const guard=setTimeout(()=>chrome.kill("SIGKILL"),25000);
 const [code]=await once(chrome,"exit");
 clearTimeout(guard);
 assert.equal(code,0,Buffer.concat(stderr).toString().slice(0,500));
 const html=Buffer.concat(stdout).toString();
 assert.match(html,/<html[^>]*data-rust-preview-browser="passed"/,html.match(/data-rust-preview-browser="[^"]*"/)?.[0]||"no completion marker");
 assert.equal(calls,1);
 assert.equal(redirect,0);
 assert.equal(resumed,1);
 const paths = ["vendor/novnc/rfb-bundle.js","vendor/xterm/addon-fit.js","vendor/xterm/xterm.css","vendor/xterm/xterm.js"];
 const bytes = (await Promise.all(paths.map(path=>readFile(join(root,path))))).reduce((sum, file)=>sum+file.length,0);
 console.log("Chromium: authenticated chat preview passed. Startup: 0/4 tool vendor requests ("+bytes+" raw vendor bytes deferred). Terminal: 3 only; desktop takeover: 1 more (mock VNC).");
} finally {
 server.closeAllConnections();
 server.close();
 await rm(dir,{force:true,recursive:true});
}
