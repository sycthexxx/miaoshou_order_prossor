import {test} from 'node:test';
import assert from 'node:assert/strict';
import {handlePluginSession,readPluginSession,expirePluginSession} from '../../extensions/procurement-helper/plugin-session.js';

function setup(){
 const local={},session={},messages=[];
 const store=data=>({
  get:async key=>({[key]:data[key]}),set:async value=>Object.assign(data,value),remove:async key=>delete data[key]
 });
 const tabs=[{id:1,url:'http://localhost:17381/#/procurement'}];
 let currentID=0,expire=false;
 globalThis.chrome={
  storage:{local:store(local),session:store(session)},permissions:{contains:async()=>true},
  scripting:{executeScript:async()=>{},getRegisteredContentScripts:async()=>[]},
  tabs:{query:async()=>tabs,sendMessage:async(id,request)=>{
   assert.equal(tabs.find(tab=>tab.id===id)?.url.startsWith(request.origin+'/'),true);
   messages.push(request);
   if(request.type==='PLUGIN_LOGIN'){
    if(request.password!=='unit-password')return {ok:false,status:401,error:'密码不正确'};
    currentID++;return {ok:true,result:{token:'unit-token-'+currentID,user:{id:currentID,username:request.username}}};
   }
   return expire?{ok:false,status:401}:{ok:true};
  }}
 };
 const login=(username,password='unit-password')=>handlePluginSession({type:'PLUGIN_LOGIN',origin:'http://localhost:17381',gifts:true,username,password});
 return {local,session,messages,login,expired:()=>{expire=true}};
}
test('plugin remembers address and name, keeps its credential in session storage and revokes the replaced login',async()=>{
 const {local,messages,login}=setup();
 const first=await login('甲');
 assert.deepEqual(first,{ok:true,origin:'http://localhost:17381',user:{id:1,username:'甲'}});
 assert.deepEqual(local,{workbenchOrigin:first.origin,workbenchUsername:'甲',includeGifts:true});
 assert.doesNotMatch(JSON.stringify([local,await readPluginSession()]),/unit-password/);
 await assert.rejects(()=>login('乙','wrong'),/密码/);
 assert.equal((await readPluginSession()).user.id,1);
 const next=await login('乙');
 assert.equal(next.user.id,2);
 assert.deepEqual(messages.at(-1),{type:'PLUGIN_LOGOUT',token:'unit-token-1',origin:first.origin});
 await expirePluginSession('unit-token-1');
 assert.equal((await handlePluginSession({type:'PLUGIN_SESSION'})).user.id,2);
 await handlePluginSession({type:'PLUGIN_LOGOUT'});
 assert.equal(await readPluginSession(),null);
 assert.equal(local.workbenchUsername,'乙');
});
test('server expiry clears plugin identity; no credential is sent to a 1688 origin',async()=>{
 const {messages,login,expired}=setup();
 await assert.rejects(()=>handlePluginSession({type:'PLUGIN_LOGIN',origin:'https://detail.1688.com',username:'buyer',password:'unit-password'}));
 assert.equal(messages.length,0);
 await login('buyer');
 expired();
 assert.deepEqual(await handlePluginSession({type:'PLUGIN_SESSION'}),{ok:true,user:null});
 assert.equal(await readPluginSession(),null);
});
