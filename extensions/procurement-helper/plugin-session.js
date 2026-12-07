import {hostPattern, refreshWorkbenchTabs, registerWorkbench, workbenchOrigin, workbenchTab} from './connection.js';

export async function readPluginSession(){
 const {pluginSession}=await chrome.storage.session.get('pluginSession');
 return pluginSession || null;
}

// The service worker is the single writer. A late 401 can only revoke its own token.
let change=Promise.resolve();
function changeSession(action){
 const next=change.then(action);
 change=next.catch(()=>{});
 return next;
}
export function expirePluginSession(token){
 return changeSession(async()=>{
  const current=await readPluginSession();
  if(current?.token===token){
   await chrome.storage.session.remove('pluginSession');
   await refreshWorkbenchTabs(current.origin).catch(()=>{});
  }
 });
}

async function relay(origin,message){
 const tab=await workbenchTab(origin);
 return chrome.tabs.sendMessage(tab.id,{...message,origin},{frameId:0});
}
async function revoke(session){
 if(session)await relay(session.origin,{type:'PLUGIN_LOGOUT',token:session.token}).catch(()=>{});
}
function publicSession(session){
 return session?{ok:true,origin:session.origin,user:session.user}:{ok:true,user:null};
}
async function login(message){
 const origin=workbenchOrigin(message.origin),username=String(message.username || '').trim();
 if(!username||!message.password)throw Error('请输入工作台账号和密码');
 if(!await chrome.permissions.contains({origins:[hostPattern(origin)]}))throw Error('请先授权采购助手访问此工作台');
 const previous=await readPluginSession();
 const reply=await relay(origin,{type:'PLUGIN_LOGIN',username,password:message.password});
 if(!reply?.ok)throw Error(reply?.error || '工作台登录失败');
 const {token,user}=reply.result || {};
 if(typeof token!=='string'||!token||!user?.id||user.username!==username)throw Error('工作台返回的登录信息无效');
 const session={origin,token,user:{id:user.id,username:user.username}};
 try{
  await registerWorkbench(chrome,origin);
  await chrome.storage.local.set({workbenchOrigin:origin,workbenchUsername:username,includeGifts:message.gifts===true});
  await chrome.storage.session.set({pluginSession:session});
 }catch(err){
  await revoke(session);
  throw err;
 }
 await refreshWorkbenchTabs(origin).catch(()=>{});
 await revoke(previous);
 return publicSession(session);
}

export async function handlePluginSession(message){
 if(message.type==='PLUGIN_LOGIN')return changeSession(()=>login(message));
 if(message.type==='PLUGIN_LOGOUT')return changeSession(async()=>{
  const previous=await readPluginSession();
  await chrome.storage.session.remove('pluginSession');
  await revoke(previous);
  if(previous)await refreshWorkbenchTabs(previous.origin).catch(()=>{});
  return publicSession(null);
 });
 if(message.type!=='PLUGIN_SESSION')throw Error('未知登录操作');
 const session=await readPluginSession();
 if(session){
  const reply=await relay(session.origin,{type:'PLUGIN_SESSION',token:session.token});
  if(reply?.status===401)await expirePluginSession(session.token);
  else if(!reply?.ok)throw Error(reply?.error || '无法验证采购助手账号');
 }
 return publicSession(await readPluginSession());
}
