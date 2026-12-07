export function workbenchOrigin(value){
 const u=new URL(String(value).trim());
 if(!['http:','https:'].includes(u.protocol)||u.username||u.password||u.pathname!=='/'||u.search||u.hash)throw Error('请填写工作台的协议、主机和端口，不包含路径');
 if(/(^|\.)1688\.com$/i.test(u.hostname.replace(/\.$/,'')))throw Error('请填写工作台地址，不能填写 1688 地址');
 return u.origin;
}
export function hostPattern(origin){const u=new URL(origin);return `${u.protocol}//${u.hostname}/*`}
export function suggestedOrigin(tabURL,saved){
 try{const u=new URL(tabURL);if(['http:','https:'].includes(u.protocol)&&['#/procurement','#/accounts','#/orders','#/products','#/suppliers','#/daily-sales','#/login'].some(p=>u.hash.startsWith(p)))return u.origin}catch{}
 return saved||'';
}
export async function registerWorkbench(chrome,origin){
 const registered=await chrome.scripting.getRegisteredContentScripts({ids:['workbench']});
 if(registered.length)await chrome.scripting.unregisterContentScripts({ids:['workbench']});
 const u=new URL(origin);
 if(!(u.protocol==='http:'&&['localhost','127.0.0.1'].includes(u.hostname)))await chrome.scripting.registerContentScripts([{id:'workbench',matches:[hostPattern(origin)],js:['bridge.js'],runAt:'document_idle'}]);
}

export async function refreshWorkbenchTabs(origin){
 const tabs=await chrome.tabs.query({url:hostPattern(origin)});
 await Promise.allSettled(tabs.filter(tab=>tab.url&&new URL(tab.url).origin===origin).map(tab=>
  chrome.scripting.executeScript({target:{tabId:tab.id},files:['bridge.js']})));
}

const connecting=new Map();
async function findWorkbench(origin){
 const tabs=await chrome.tabs.query({url:hostPattern(origin)});
 let tab=tabs.find(tab=>tab.url&&new URL(tab.url).origin===origin);
 if(!tab)tab=await chrome.tabs.create({url:origin+'/#/procurement',active:false});
 for(let i=0;tab.status==='loading'&&i<60;i++){
  await new Promise(resolve=>setTimeout(resolve,250));
  tab=await chrome.tabs.get(tab.id);
 }
 if(!tab.url||new URL(tab.url).origin!==origin)throw Error('工作台地址已变更，请检查插件设置');
 await chrome.scripting.executeScript({target:{tabId:tab.id},files:['bridge.js']});
 return tab;
}
export function workbenchTab(origin){
 if(!connecting.has(origin))connecting.set(origin,findWorkbench(origin).finally(()=>connecting.delete(origin)));
 return connecting.get(origin);
}
