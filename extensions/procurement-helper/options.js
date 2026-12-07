import {workbenchOrigin,hostPattern,suggestedOrigin} from './connection.js';

const form=document.querySelector('#form'),originField=form.elements.origin;
const {username,password,gifts,login,logout}=form.elements;
const identity=document.querySelector('#identity'),result=document.querySelector('#result');

function showSession(user,origin){
 identity.textContent=user?'已登录 '+user.username+' · '+origin:'尚未登录采购助手';
 logout.hidden=!user;
 login.textContent=user?'登录并切换账号':'登录采购助手';
}
function enable(enabled){login.disabled=!enabled;logout.disabled=!enabled}

async function setup(){
 enable(false);
 const saved=await chrome.storage.local.get(['workbenchOrigin','workbenchUsername','includeGifts']);
 const [tab]=await chrome.tabs.query({active:true,currentWindow:true});
 originField.value=saved.workbenchOrigin || suggestedOrigin(tab?.url);
 username.value=saved.workbenchUsername || '';
 gifts.checked=saved.includeGifts===true;
 const session=await chrome.runtime.sendMessage({type:'PLUGIN_SESSION'});
 if(!session?.ok){
  const {pluginSession}=await chrome.storage.session.get('pluginSession');
  showSession(pluginSession?.user,pluginSession?.origin);
  throw Error(session?.error || '无法验证登录状态');
 }
 showSession(session.user,session.origin);
}
setup().catch(e=>{result.textContent=e.message}).finally(()=>enable(true));

gifts.addEventListener('change',async()=>{
 try{await chrome.storage.local.set({includeGifts:gifts.checked});result.textContent='赠品设置已保存。'}
 catch{result.textContent='赠品设置保存失败'}
});
form.addEventListener('submit',async e=>{
 e.preventDefault();enable(false);result.textContent='正在连接工作台…';
 try{
  const origin=workbenchOrigin(originField.value);
  if(!await chrome.permissions.request({origins:[hostPattern(origin)]}))throw Error('请授权采购助手访问此工作台');
  const request={type:'PLUGIN_LOGIN',origin,username:username.value.trim(),password:password.value,gifts:gifts.checked};
  password.value='';
  const session=await chrome.runtime.sendMessage(request);
  if(!session?.ok)throw Error(session?.error || '登录失败');
  showSession(session.user,session.origin);
  result.textContent='已连接，将按此账号的授权店铺查询采购信息。';
 }catch(e){result.textContent=e.message}finally{password.value='';enable(true)}
});
logout.addEventListener('click',async()=>{
 enable(false);
 try{
  const reply=await chrome.runtime.sendMessage({type:'PLUGIN_LOGOUT'});
  if(!reply?.ok)throw Error(reply?.error || '退出失败');
  showSession(null);password.value='';result.textContent='已退出采购助手。';
 }catch(e){result.textContent=e.message}finally{enable(true)}
});
