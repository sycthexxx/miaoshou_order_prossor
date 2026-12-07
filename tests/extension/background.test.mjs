import {test,beforeEach} from 'node:test';
import assert from 'node:assert/strict';

const origin='http://192.168.1.104:17381',url='https://detail.1688.com/offer/100.html';
const local={},session={},tabs=new Map(),relays=[];
let receive,removeTab,nextId,workbenchUser,offers,relayFailure,candidateReply;
const snapshot=(account='1',quantity=4)=>({version:1,url,offerId:'100',account,title:'采购商品',createdAt:Date.now(),variants:[{spec:'黑色,M',quantity}]});
const available=(account,name,quantity)=>({account,name,snapshot:snapshot(account,quantity)});
function storage(data){
 return {
  get:async key=>{
   if(key==null)return {...data};
   const keys=typeof key==='string'?[key]:Array.isArray(key)?key:Object.keys(key);
   return Object.fromEntries(keys.map(k=>[k,data[k]??(typeof key==='object'&&!Array.isArray(key)?key[k]:undefined)]));
  },
  set:async values=>Object.assign(data,values),
  remove:async keys=>{for(const key of [keys].flat())delete data[key]}
 };
}
function createTab(url,active=true){const tab={id:++nextId,url,status:'complete',active};tabs.set(tab.id,tab);return tab}
globalThis.chrome={
 runtime:{id:'helper',getManifest:()=>({version:'test'}),onMessage:{addListener:fn=>{receive=fn}},onInstalled:{addListener(){}},onStartup:{addListener(){}}},
 storage:{local:storage(local),session:storage(session),onChanged:{addListener(){}}},
 scripting:{executeScript:async()=>{}},
 permissions:{contains:async()=>true},
 tabs:{
  query:async()=>Array.from(tabs.values()),
  create:async({url,active})=>createTab(url,active),
  get:async id=>{if(!tabs.has(id))throw Error('closed');return tabs.get(id)},
  update:async(id,values)=>Object.assign(tabs.get(id),values),
  remove:async id=>{tabs.delete(id);removeTab?.(id)},
  onRemoved:{addListener:fn=>{removeTab=fn}},
  sendMessage:async(id,message,options)=>{
   relays.push({id,message,options});
   if(message.type==='WORKBENCH_USER')return {ok:true,result:{id:workbenchUser}};
   if(message.type==='GET_WORKSPACE_OFFERS')return {ok:true,result:{gifts:!!message.gifts,matches:offers}};
   if(message.type==='GET_PURCHASE_OFFER'){
    if(message.candidateGroup&&candidateReply)return candidateReply(message);
    const match=offers.find(o=>o.account===message.account);
    return {ok:true,result:{found:!!match?.snapshot,snapshot:match?.snapshot}};
   }
   return relayFailure||{ok:true,result:{assigned:1}};
  }
 }
};
await import('../../extensions/procurement-helper/background.js');
function setEmployee(id=17,token='employee-17'){
 session.pluginSession={origin,token,user:{id,username:'员工'+id}};
}
beforeEach(()=>{
 tabs.clear();relays.length=0;nextId=100;relayFailure=null;candidateReply=null;workbenchUser=17;
 for(const storage of [local,session])for(const key of Object.keys(storage))delete storage[key];
 Object.assign(local,{workbenchOrigin:origin,includeGifts:true});
 setEmployee();offers=[available('1','甲账号',4),available('2','乙账号',12)];
});
function sender(tab){return {id:chrome.runtime.id,frameId:0,tab,url:tab.url}}
function call(message,sender){return new Promise(resolve=>receive(message,sender,resolve))}
const lookup=(tab,params={})=>call({type:'GET_PROCUREMENT',...params},sender(tab));
function writes(){return relays.filter(r=>['SAVE_CAPTURED_SUPPLIER','SAVE_SOURCE_STATUS','PUT_PURCHASE_MAPPING'].includes(r.message.type))}
function handoff(tab,values={}){
 return call({type:'OPEN_PROCUREMENT',payload:{...snapshot('1',2),shop:'shop1',gifts:false,...values}},sender(tab));
}

test('direct lookup uses assigned shops and requires a choice for shared offers; unavailable accounts cannot be selected',async()=>{
 const offer=createTab(url);
 offers=[available('1','甲账号',4),{account:'2',name:'乙账号',busy:true}];
 const result=await lookup(offer);
 assert.equal(result.ok,true);
 assert.equal(result.task,null);
 assert.deepEqual(result.choices.map(({account,name,busy})=>[account,name,!!busy]),[['1','甲账号',false],['2','乙账号',true]]);
 assert.equal(result.choices.some(o=>o.snapshot),false);
 const request=relays.find(r=>r.message.type==='GET_WORKSPACE_OFFERS');
 assert.equal(request.message.origin,origin);
 assert.equal(request.message.token,'employee-17');
 assert.equal(request.message.gifts,true);
 assert.deepEqual(request.options,{frameId:0});
 for(const account of ['2','99'])assert.ok(!(await lookup(offer,{account})).task);
 const picked=await lookup(offer,{account:'1'});
 assert.equal(picked.task.account,'1');
 assert.equal(picked.task.accountName,'甲账号');
 assert.equal(picked.task.variants[0].quantity,4);
 assert.ok(picked.task.taskId);
 assert.equal(JSON.stringify(picked.task).includes('employee-17'),false);
 const refreshed=await lookup(offer,{refresh:true});
 assert.equal(refreshed.choices.length,2);
 assert.ok(!(await call({type:'REPORT_SUPPLIER',name:'甲厂',taskId:picked.task.taskId},sender(offer))).ok);
 assert.equal(writes().length,0);
});
test('single-match and empty results are limited to the employee query, with no global default account',async()=>{
 const offer=createTab(url);
 offers=[available('2','乙账号',12)];
 const {task}=await lookup(offer);
 assert.equal(task.account,'2');
 assert.equal(task.direct,true);
 assert.equal(task.variants[0].quantity,12);
 offers=[];
 const empty=await lookup(offer,{refresh:true});
 assert.ok(!empty.task);
 assert.ok(empty.reason);
 assert.equal(relays.some(({message:m})=>m.type==='GET_PLUGIN_QUERY_SETTINGS'),false);
});
test('workbench handoff keeps the shop, gift and quantity selection and checks both logged-in identities',async()=>{
 const workbench=createTab(origin+'/#/procurement');
 const initial=await handoff(workbench);
 assert.equal(initial.ok,true);
 const offer=[...tabs.values()].find(t=>t.url===url);
 const {task}=await lookup(offer);
 assert.equal(task.account,'1');
 assert.equal(task.variants[0].quantity,2);
 const scope=relays.find(({message:m})=>m.type==='GET_PURCHASE_OFFER').message;
 assert.equal(scope.shop,'shop1');
 assert.equal(scope.gifts,false);
 assert.equal(scope.token,'employee-17');
 assert.equal(relays.find(({message:m})=>m.type==='WORKBENCH_USER').message.token,undefined);
 workbenchUser=29;
 assert.equal((await handoff(workbench)).ok,false);
 const other=createTab('http://127.0.0.1:17381/#/procurement');
 assert.equal((await handoff(other)).ok,false);
 assert.equal((await call({type:'OPEN_PROCUREMENT',payload:snapshot()},{...sender(workbench),frameId:1})).ok,false);
});
test('candidate handoff pins only its 18 units to that tab and rejects changed leases and legacy responses',async()=>{
 const workbench=createTab(origin+'/#/procurement');
 const candidateGroup='unresolved:多个候选货源，待确认:["tiktok","4","p123"]';
 const candidateKey='1688:100';
 const batch={...snapshot('1',18),candidateGroup,candidateKey,leaseId:73};
 // An unrelated resolved group for the same offer can never validate this selection.
 offers=[available('1','甲账号',40)];
 assert.equal((await handoff(workbench,batch)).ok,false);
 for(const invalid of [{leaseId:0},{leaseId:undefined},{candidateGroup:null},{candidateKey:undefined}]){
  assert.equal((await handoff(workbench,{...batch,...invalid})).ok,false);
 }
 candidateReply=()=>({ok:true,result:{found:true,snapshot:{...batch,candidateKey:'other:100'}}});
 assert.equal((await handoff(workbench,batch)).ok,false);
 assert.equal(tabs.size,1);
 candidateReply=m=>{
  assert.equal(m.shop,'shop1');assert.equal(m.gifts,false);
  assert.equal(m.candidateGroup,candidateGroup);assert.equal(m.candidateKey,candidateKey);assert.equal(m.leaseId,73);
  return {ok:true,result:{found:true,snapshot:batch}};
 };
 assert.equal((await handoff(workbench,batch)).ok,true);
 const pinned=[...tabs.values()].find(t=>t.url===url);
 const {task}=await lookup(pinned);
 assert.equal(task.candidateGroup,candidateGroup);assert.equal(task.candidateKey,candidateKey);assert.equal(task.leaseId,73);
 assert.deepEqual(task.variants,[{spec:'黑色,M',quantity:18}]);
 const independent=await lookup(createTab(url));
 assert.equal(independent.task.variants[0].quantity,40);
 assert.equal(independent.task.candidateGroup,undefined);
 candidateReply=()=>({ok:false,status:409,error:'厂家操作权已结束'});
 for(const type of ['GET_PROCUREMENT','CHECK_PROCUREMENT_TASK','REPORT_SUPPLIER','GET_PROCUREMENT_MAPPING','PUT_PROCUREMENT_MAPPING','REPORT_SOURCE_STATUS']){
  const result=await call({type,taskId:task.taskId,name:'甲厂'},sender(pinned));
  assert.equal(result.ok,false);
  assert.match(result.error,/操作权/);
 }
 assert.equal(writes().length,0);
});
test('writes stay with the selected offer and reject closed, renewed and signed-out tasks',async()=>{
 const offer=createTab(url);
 const first=await lookup(offer,{account:'1'});
 const second=await lookup(offer,{account:'2'});
 const report=(taskId,identity=sender(offer))=>call({type:'REPORT_SUPPLIER',taskId,name:'乙厂',productId:'777',origin:'https://example.invalid'},identity);
 const otherTab=createTab(url);
 await lookup(otherTab,{account:'1'});
 assert.equal((await report(second.task.taskId,sender(otherTab))).ok,false);
 assert.equal((await report(first.task.taskId)).ok,false);
 assert.equal((await report(second.task.taskId,{...sender(offer),url:'https://detail.1688.com/offer/200.html'})).ok,false);
 assert.equal((await report(second.task.taskId,{...sender(offer),frameId:1})).ok,false);
 assert.equal(writes().length,0);
 assert.equal((await report(second.task.taskId)).ok,true);
 assert.equal(writes()[0].message.account,'2');
 assert.equal(writes()[0].message.productId,'100');
 assert.equal(writes()[0].message.token,'employee-17');
 setEmployee(29,'employee-29');
 assert.equal((await report(second.task.taskId)).ok,false);
 delete session.pluginSession;
 assert.ok(!(await lookup(offer)).task);
 assert.equal((await report(second.task.taskId)).ok,false);
 assert.equal(writes().length,1);
});
test('mapping conflicts and source-status updates use the selected account and task',async()=>{
 const offer=createTab(url);
 const {task}=await lookup(offer,{account:'2'});
 const send=(type,fields={})=>call({type,taskId:task.taskId,...fields},sender(offer));
 for(const type of ['GET_PROCUREMENT_MAPPING','PUT_PROCUREMENT_MAPPING','REPORT_SOURCE_STATUS']){
  assert.equal((await send(type,{taskId:'obsolete'})).ok,false);
 }
 await send('GET_PROCUREMENT_MAPPING');
 assert.equal(relays.at(-1).message.type,'GET_PURCHASE_MAPPING');
 const mapping={version:2,colors:{'浅咖啡':'浅咖'},skus:{}};
 relayFailure={ok:false,status:409,error:'其他电脑已修改',result:{revision:4,mapping}};
 const result=await send('PUT_PROCUREMENT_MAPPING',{revision:3,mapping});
 assert.equal(result.status,409);
 assert.equal(result.result.revision,4);
 assert.equal(relays.at(-1).message.account,'2');
 assert.deepEqual(relays.at(-1).message.mapping,mapping);
 relayFailure=null;
 await send('REPORT_SOURCE_STATUS',{state:'invalid',reason:'货源已下架'});
 const stored=relays.at(-1).message;
 assert.equal(stored.type,'SAVE_SOURCE_STATUS');
 assert.equal(stored.state,'invalid');
 assert.equal(stored.productId,'100');
 assert.equal(stored.account,'2');
 await chrome.tabs.remove(offer.id);
 assert.equal((await send('GET_PROCUREMENT_MAPPING')).ok,false);
});
