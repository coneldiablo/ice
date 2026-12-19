"use strict";
const $ = id => document.getElementById(id);
const alphabet = /^[A-Za-z0-9_-]{64}$/;
const roomCode = location.hash.slice(1);
const hosting = !roomCode;
const bytes = n => crypto.getRandomValues(new Uint8Array(n));
const hex = data => Array.from(data, b => b.toString(16).padStart(2, "0")).join("");
const b64 = data => btoa(String.fromCharCode(...data)).replaceAll("+","-").replaceAll("/","_").replaceAll("=","");
const unbase = text => Uint8Array.from(atob(text.replaceAll("-","+").replaceAll("_","/")), c => c.charCodeAt(0));
const safeName = s => typeof s === "string" && /^[\p{L}\p{N}_-]{1,20}$/u.test(s);
const relays = ["wss://broker.emqx.io:8084/mqtt","wss://mqtt.iotbhai.io/mqtt"];
const peers = new Map(), brokers = [], historyLines = [], seen = new Set();
let who = hex(bytes(12));
const resume = hex(bytes(24));
const initial = ["Адели","Криль","Айсберг","Косатка","Полярник","Морж","Кит","Тюлень"];
let name = (hosting?"Капитан":initial[bytes(1)[0]%initial.length])+"-"+(100+new Uint16Array(bytes(2).buffer)[0]%900);
let pin, access, invitation, root, current, running=false, finished=false, live=false, members=[], startTime, pendingProbe;
let condition={nests:751527,wind:0,deg:0,sample:0};
let ready;
const boot = new Promise((resolve,reject) => {
  ready=resolve;
  (async () => {
    const go=new Go();
    const response=await fetch("./ice.wasm?v=1");
    if(!response.ok) throw Error("WASM");
    const result=await WebAssembly.instantiate(await response.arrayBuffer(),go.importObject);
    go.run(result.instance).catch(reject);
  })().catch(reject);
});
function status(label,ok=false){
  $("state").textContent=label;
  $("state").classList.toggle("online",ok);
  live=ok;
  $("message").disabled=!ok;
  $("send").disabled=!ok;
}
function notice(text){
  $("notice").textContent=text;
  $("notice").hidden=false;
  clearTimeout(notice.timer);
  notice.timer=setTimeout(()=>$("notice").hidden=true,3500);
}
function setPeople(list) {
  members=list;
  $("people").replaceChildren();
  $("number").textContent=list.length;
  for (const p of list) {
    const li=document.createElement("li"), dot=document.createElement("i");
    dot.textContent=Array.from(p.name)[0].toUpperCase();
    li.append(dot,document.createTextNode(p.name+(p.id===who?" · вы":"")));
    $("people").append(li);
  }
  $("roster").textContent=list.length+" / 6";
  if(list.length>1){
    $("emptyTitle").textContent="Все на связи";
    $("emptyText").textContent="В комнате "+list.map(p=>p.name).join(", ")+". Напиши первое сообщение.";
  }else if(hosting){
    $("emptyTitle").textContent="Все на льдину!";
    $("emptyText").textContent="Отправь приглашение друзьям. Пока ты здесь, комната открыта.";
  }
}
function renderLine(m){
  if (seen.has(m.key))return;
  seen.add(m.key);
  if(seen.size>500)seen.delete(seen.values().next().value);
  $("empty").hidden=true;
  const item=document.createElement("article");
  item.className=m.from===who?"self":"other";
  const meta=document.createElement("header"),txt=document.createElement("p");
  const stamp=new Date(m.at).toLocaleTimeString("ru-RU",{hour:"2-digit",minute:"2-digit"});
  meta.textContent=(m.from===who?"Вы":m.name)+(m.to?" · лично "+(m.from===who?m.to:"вам"):"")+"   "+stamp;
  txt.textContent=m.body;
  item.append(meta,txt);
  const el=$("messages");
  const bottom=el.scrollHeight-el.scrollTop-el.clientHeight<110;
  el.append(item);
  while(el.childElementCount>200)el.firstElementChild.remove();
  if(bottom||m.from===who)el.scrollTop=el.scrollHeight;
  if(document.hidden)document.title="Новое сообщение · reChat";
}
document.addEventListener("visibilitychange",()=>{if(!document.hidden){document.title="reChat · Льдина";tick()}});
async function fetchJSON(url,limit){
  const res=await fetch(url,{redirect:"error",cache:"no-store",credentials:"omit",signal:AbortSignal.timeout(5500)});
  if(!res.ok)throw Error();
  const stream=res.body.getReader();
  let size=0, buf="";
  const decode=new TextDecoder();
  while(true){
    const {value,done}=await stream.read();
    if(done)break;
    size+=value.length;
    if(size>limit){stream.cancel();throw Error()}
    buf+=decode.decode(value,{stream:true});
  }
  return JSON.parse(buf+decode.decode());
}
function validNest(o){
  return o && o.site_id==="PETE" && o.species_id==="ADPE" && o.type==="nests" &&
    [o.id,o.year,o.season,o.count].every(v=>Number.isSafeInteger(v)&&v>0&&v<2**31) &&
    (!o.date||(/^\d{4}-\d{2}-\d{2}$/.test(o.date)&&new Date(o.date).getUTCFullYear()===o.year));
}
const recent=(a,b)=>a.season-b.season||a.year-b.year||String(a.date||"").localeCompare(b.date||"")||a.id-b.id;
let cached;
async function census(){
  try{
    const data=await fetchJSON("https://penguinmap.com/api/v1/observations/?site_id=PETE&species=ADPE&type=nests&page_size=5000",2097152);
    if(!data.next){
      const o=data.results.filter(validNest).sort(recent).at(-1);
      if(o&&(!cached||recent(o,cached)>=0)){
        cached=o;
        condition.nests=o.count;
        try{localStorage.setItem("ice.nests.v1",JSON.stringify(o))}catch{}
      }
    }
  }catch{}
  showWeather(snapshot());
}
async function wind(){
  try{
    const w=(await fetchJSON("https://api.open-meteo.com/v1/forecast?latitude=-65.176&longitude=-64.137&current=wind_speed_10m,wind_direction_10m&wind_speed_unit=kmh&timezone=UTC",32768)).current;
    const time=Date.parse(w.time+"Z"),age=Date.now()-time;
    if(age>=-1200000 && age<7200000 && time>=condition.sample*1000 &&
        Number.isFinite(w.wind_speed_10m)&&w.wind_speed_10m>=0&&w.wind_speed_10m<=600&&
        Number.isInteger(w.wind_direction_10m)&&w.wind_direction_10m>=0&&w.wind_direction_10m<=360){
      Object.assign(condition,{sample:time/1000,wind:Math.round(w.wind_speed_10m*10),deg:w.wind_direction_10m%360});
    }
  }catch{}
  showWeather(snapshot());
}
function snapshot(){
  if(Date.now()/1000-condition.sample>7200)return {...condition,wind:0,deg:0,sample:0};
  return {...condition};
}
function showWeather(c){
  $("nests").textContent=c.nests.toLocaleString("ru-RU")+" гнёзд";
  $("place").textContent=c.nests===751527?"Дейнджер · резерв":"Остров Петерман";
  $("wind").textContent=(c.weather||c.sample)?((c.weather?c.wind:c.wind/10).toLocaleString("ru-RU")+" км/ч · "+c.deg+"°"):"Нет данных";
}
function call(id,op,value=null){return window.iceCore(id,op,value)}
function send(p,m){
  if(!call(p.id,"send",JSON.stringify(m))){drop(p);return false}
  return true;
}
function others(){return [...peers.values()].filter(p=>p.user)}
function publishRoster(){
  const list=[{name,id:who},...others().map(p=>p.user)];
  setPeople(list);
  for(const p of others())send(p,{kind:"roster",list});
}
function relayText(user,body,peer){
  if(typeof body!=="string"||body.length>2000||!body.trim())return;
  let to="", target;
  if(/^\/msg(?:\s|$)/.test(body)){
    const match=body.match(/^\/msg\s+(\S+)\s+([\s\S]+)/);
    target=match && members.find(u=>u.name===match[1]);
    if(!target||target.id===user.id){
      const text="Личное сообщение — /msg Ник текст. Проверьте ник участника.";
      return peer?send(peer,{kind:"notice",text}):notice(text);
    }
    to=target.name; body=match[2];
  }else if(/^\/roll(?:\s|$)/.test(body)){
    const max=Math.min(1000000,Math.max(2,Math.floor(+body.split(/\s+/)[1]||100)));
    body="🎲 "+(1+Math.floor(Math.random()*max))+" из "+max;
  }else if(body.startsWith("/me ")){body="✦ "+user.name+" "+body.slice(4)}
  const m={kind:"line",from:user.id,name:user.name,body,to,key:hex(bytes(12)),at:Date.now()};
  if(!target){
    historyLines.push(m);
    if(historyLines.length>50)historyLines.shift();
  }
  if(!target||target.id===who||user.id===who)renderLine(m);
  for(const p of others())if(!target||p===peer||p.user.id===target.id)send(p,m);
}
function unique(user){
  const base=user.name.slice(0,16);
  let i=1;
  while(members.some(u=>u.id!==user.id&&u.name.toLowerCase()===user.name.toLowerCase()))user.name=base+"-"+(++i);
}
function process(p,m){
  if(!m || typeof m!=="object")return;
  p.last=Date.now();
  if(hosting){
    if(!p.user){
      if(m.kind!=="join"||m.access!==access||!safeName(m.name)||!/^[a-f0-9]{48}$/.test(m.resume)){drop(p);return}
      let assigned=hex(bytes(12));
      for(const old of others())if(old.resume===m.resume){assigned=old.user.id;drop(old)}
      p.resume=m.resume;
      if(others().length>=5){send(p,{kind:"full"});setTimeout(()=>drop(p),500);return}
      p.user={name:m.name,id:assigned};unique(p.user);
      send(p,{kind:"welcome",name:p.user.name,id:assigned});
      publishRoster();
      for(const line of historyLines)send(p,line);
      return;
    }
    if(m.kind==="ping")send(p,{kind:"pong"});
    if(m.kind==="bye")drop(p);
    if(m.kind==="rename"&&safeName(m.name)){
      p.user.name=m.name;unique(p.user);publishRoster();
    }
    if(m.kind==="text")relayText(p.user,m.body,p);
  }else{
    if(m.kind==="full"){finished=true;status("Все 6 мест заняты");$("emptyTitle").textContent="Комната заполнена";$("emptyText").textContent="Когда освободится место, открой приглашение ещё раз.";return}
    if(m.kind==="welcome"){p.joined=true;who=m.id;name=m.name;status("В сети",true);$("who").textContent=name;return}
    if(!p.joined)return;
    if(m.kind==="bye"){finished=true;status("Комната закрыта");return}
    if(m.kind==="roster"&&Array.isArray(m.list)){
      setPeople(m.list);
      const mine=members.find(u=>u.id===who);
      if(mine){name=mine.name;$("who").textContent=name}
    }
    if(m.kind==="line")renderLine(m);
    if(m.kind==="notice")notice(m.text);
  }
}
function drop(p){
  if(!peers.delete(p.id))return;
  call(p.id,"close");
  if(hosting){if(p.user)publishRoster()}
  else if(current===p){
    current=null;startTime=Date.now();
    if(!finished){status("Восстанавливаем связь…");pendingProbe=null}
  }
}
window.iceEvent=(id,kind,data)=>queueMicrotask(()=>{
  if(kind==="ready"){ready(data);return}
  const p=peers.get(id);
  if(!p)return;
  switch(kind){
    case "wire":transmit(p.b,p.sid,data);break;
    case "closed":drop(p);break;
    case "secure":
      p.secure=true;
      if(!hosting){showWeather(data);send(p,{kind:"join",name,resume,access})}
      break;
    case "message":
      try{process(p,JSON.parse(data))}catch{drop(p)}
      break;
  }
});
function transmit(b,sid,data){
  if(b.up)b.client.publish(root+(hosting?"/out/":"/in/")+sid,data,{qos:0,retain:false});
}
function startPeer(b,sid){
  const id=b.i+":"+sid;
  if(peers.size>=14)return;
  const p={id,b,sid,last:Date.now()};
  peers.set(id,p);
  if(!call(id,"open",{host:hosting,pin,...snapshot()})){peers.delete(id);return}
  return p;
}
function receive(b,topic,data,packet){
  if(!b.up||finished||!data.length||data.length>20480||packet.retain)return;
  const sid=topic.split("/").pop();
  if(!/^[a-f0-9]{24}$/.test(sid))return;
  if(data.length===1){
    if(hosting&&data[0]===1){transmit(b,sid,new Uint8Array([2]));return}
    if(!hosting&&data[0]===2&&!current&&pendingProbe===sid){
      current=startPeer(b,sid);
      status("Проверяем приглашение…");
    }
    return;
  }
  let peer=peers.get(b.i+":"+sid);
  if(!peer&&hosting&&data[0]===22&&data.length>=5)peer=startPeer(b,sid);
  if(peer && !call(peer.id,"wire",data))drop(peer);
}
function probe(){
  if(hosting||current||finished)return;
  if(pendingProbe&&Date.now()-probe.last<4000)return;
  pendingProbe=hex(bytes(12));probe.last=Date.now();
  for(const b of brokers){
    if(!b.up)continue;
    const sid=pendingProbe;
    if(b.previous)b.client.unsubscribe(root+"/out/"+b.previous);
    b.previous=sid;
    b.client.subscribe(root+"/out/"+sid,(e,g)=>{
      if(!e&&g?.[0]?.qos<128&&pendingProbe===sid&&!current)transmit(b,sid,new Uint8Array([1]));
    });
  }
}
function connectionChanged(){
  if(finished)return;
  const ok=brokers.some(b=>b.up);
  if(hosting){
    status(ok?"В сети":"Подключаемся…",ok);
    $("copy").disabled=!ok;
    $("invite").disabled=!ok;
  } else if(!current&&ok){
    pendingProbe=null;
    probe();
  }
}
function connect(url,i){
  const c=mqtt.connect(url,{clean:true,keepalive:32,connectTimeout:10000,reconnectPeriod:4500,
    resubscribe:false,queueQoSZero:false,clientId:"ice"+hex(bytes(10))});
  const b={i,client:c,up:false};
  brokers.push(b);
  c.on("error",()=>{});
  c.on("connect",()=>{
    if(hosting)c.subscribe(root+"/in/+",(err,g)=>{
      if(err||!g||g[0]?.qos>=128)return;
      b.up=true;connectionChanged();
    });
    else{b.up=true;connectionChanged()}
  });
  c.on("message",(t,d,p)=>receive(b,t,d,p));
  c.on("close",()=>{
    b.up=false;
    for(const p of [...peers.values()])if(p.b===b)drop(p);
    connectionChanged();
  });
}
function tick(){
  if(!running||finished)return;
  const now=Date.now();
  for(const p of [...peers.values()]){
    if(now-p.last>((p.user||p.joined)?95000:23000)){drop(p);continue}
    if(!hosting&&p.joined&&(!p.ping||now-p.ping>20000)){p.ping=now;send(p,{kind:"ping"})}
  }
  if(!hosting&&!current){
    if(now-startTime>1000*60*3 && !members.some(u=>u.id!==who)){
      status("Комната недоступна");
      $("emptyTitle").textContent="Нет связи с комнатой";
      $("emptyText").textContent="Попроси создателя проверить вкладку и прислать новое приглашение.";
      finished=true;for(const b of brokers)b.client.end(true);return;
    }
    probe();
    if(now-startTime>18000){
      status("Ждём создателя комнаты…");
      $("emptyTitle").textContent="Пока нет связи";
      $("emptyText").textContent="Проверь, открыта ли вкладка у создателя. Пробуем подключиться снова.";
    }
  }
  if(hosting&&!live&&now-startTime>18000)status("Сеть недоступна · повторяем…");
}
async function start(){
  if(running)return;
  running=true;
  $("start").disabled=true;
  $("start").textContent="Открываем чат…";
  try{
    const ownPin=await boot;
    if(hosting){
      if(!safeName($("nick").value.trim()))throw Error("name");
      name=$("nick").value.trim();
      pin=ownPin;
      const secret=bytes(16);
      access=hex(secret);
      invitation=location.origin+location.pathname+"#"+b64([...pin.match(/../g).map(x=>parseInt(x,16)),...secret]);
      try{const o=JSON.parse(localStorage.getItem("ice.nests.v1"));if(validNest(o)){cached=o;condition.nests=o.count}}catch{}
      await Promise.all([census(),wind()]);
      setInterval(census,6*3600000);
      setInterval(wind,1800000);
    }else{
      if(!alphabet.test(roomCode))throw Error("invite");
      const data=unbase(roomCode);
      pin=hex(data.slice(0,32));access=hex(data.slice(32));
    }
    root="rechat-ice/1/"+pin.slice(0,32);
    $("welcome").hidden=true;$("room").hidden=false;
    $("who").textContent=name;$("copy").hidden=!hosting;$("invite").hidden=!hosting;
    $("emptyText").textContent=hosting?"Отправь приглашение друзьям. Пока ты здесь, комната открыта.":"Подключаемся по приглашению. Можно поменять ник в меню комнаты.";
    $("exit").textContent=hosting?"Закрыть комнату":"Выйти из чата";
    setPeople([{name,id:who}]);
    status("Подключаемся…");
    startTime=Date.now();
    relays.forEach(connect);
    setInterval(tick,2200);
  }catch(e){
    running=false;
    $("warning").textContent=e.message==="name"?"Ник может содержать до 20 букв, цифры, дефис и _":e.message==="invite"?"Приглашение неполное. Попроси прислать всю ссылку.":"Не удалось открыть чат. Обнови страницу или попробуй другой браузер.";
    $("warning").hidden=false;
    $("start").textContent="Попробовать снова";
    $("start").disabled=false;
  }
}
async function copy(){
  try{await navigator.clipboard.writeText(invitation);notice("Приглашение скопировано")}
  catch{$("fallback").value=invitation;$("manual").showModal();$("fallback").select()}
}
$("nick").value=name;
$("entry").onsubmit=e=>{e.preventDefault();start()};
$("copy").onclick=$("invite").onclick=copy;
$("menu").onclick=()=>$("details").showModal();
$("who").onclick=()=>{$("newname").value=name;$("rename").showModal()};
$("change").onsubmit=e=>{
  e.preventDefault();
  const n=$("newname").value.trim();
  if(!safeName(n))return;
  if(hosting){
    const u={name:n,id:who};unique(u);name=u.name;$("who").textContent=name;publishRoster();
  }else if(current?.joined)send(current,{kind:"rename",name:n});
  else{name=n;$("who").textContent=n}
  $("rename").close();
};
$("compose").onsubmit=e=>{
  e.preventDefault();
  const body=$("message").value.trim();
  if(!body||!live)return;
  if(hosting)relayText({name,id:who},body);else if(!current?.joined||!send(current,{kind:"text",body}))return;
  $("message").value="";$("message").focus();
};
function leave(){
  if(finished)return;
  finished=true;
  for(const p of peers.values())if(p.user||p.joined)send(p,{kind:"bye"});
}
$("exit").onclick=()=>{
  leave();
  $("details").close();status("Чат закрыт");
  setTimeout(()=>location.replace(location.pathname),350);
};
window.addEventListener("pagehide",leave);
window.addEventListener("pageshow",e=>{if(e.persisted)location.reload()});
window.addEventListener("hashchange",()=>location.reload());
if(hosting && new URLSearchParams(location.search).has("go"))start();
if(!hosting){
  $("intro").textContent="Входим в комнату";
  $("explain").textContent="Проверяем приглашение и настраиваем шифрование.";
  $("entry").hidden=true;
  start();
}
boot.catch(()=>{$("warning").hidden=false;$("warning").textContent="Не загрузилось шифрование. Обнови страницу."});
