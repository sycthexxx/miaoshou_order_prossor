(()=>{
 if(typeof globalThis.__opProcurementBridge?.refresh==='function'){globalThis.__opProcurementBridge.refresh();return}
 function state(ready,error=''){
  document.documentElement.dataset.opProcurementBridgeReady=ready?chrome.runtime.getManifest().version:'';
  document.documentElement.dataset.opProcurementCandidates=ready?'1':'';
  document.documentElement.dataset.opProcurementBridgeError=error;
  window.dispatchEvent(new CustomEvent('op-procurement-bridge-status'));
 }
 async function refresh(){try{const r=await chrome.runtime.sendMessage({type:'BRIDGE_STATUS'});state(!!r?.ok,r?.error||'')}catch{state(false,'插件已更新，请刷新工作台页面')}}
 globalThis.__opProcurementBridge={refresh};
 chrome.runtime.onMessage.addListener((message,sender,reply)=>{
  if(sender.id!==chrome.runtime.id)return;
  if(message.type==='REFRESH_WORKBENCH_BRIDGE'){void refresh().then(()=>reply({ok:true}));return true}
  const {type,origin,account,productId,token}=message;
  let method='GET',url,body;
  const offerQuery='?gifts='+(message.gifts?1:0);
  switch(type){
   case 'WORKBENCH_USER':case 'PLUGIN_SESSION':url='/api/session';break;
   case 'PLUGIN_LOGIN':url='/api/procurement/session/login';method='POST';body={username:message.username,password:message.password};break;
   case 'PLUGIN_LOGOUT':url='/api/logout';method='POST';break;
   case 'GET_WORKSPACE_OFFERS':url='/api/workspace/procurement/offers/'+productId+offerQuery;break;
   case 'RECORD_COLLECT_CLICK':
    url='/api/workspace/collect-box/offers/'+encodeURIComponent(productId)+'/clicks';method='POST';body={id:message.id};break;
   case 'GET_PURCHASE_OFFER':
    url='/api/accounts/'+account+'/procurement/offers/'+productId+offerQuery+(message.shop?'&shop='+encodeURIComponent(message.shop):'');
    if('candidateGroup' in message||'candidateKey' in message||'leaseId' in message){
     if(![message.candidateGroup,message.candidateKey].every(key=>typeof key==='string'&&key.trim())||!Number.isSafeInteger(message.leaseId)||message.leaseId<=0){
      reply({ok:false,error:'候选货源缺少本次采购占用，请重新选用。'});return;
     }
     url+='&candidateGroup='+encodeURIComponent(message.candidateGroup)+'&candidateKey='+encodeURIComponent(message.candidateKey)+'&leaseId='+message.leaseId;
    }
    break;
   case 'SAVE_SOURCE_STATUS':
    url='/api/accounts/'+account+'/source-status/'+productId;method='PUT';
    body={state:message.state,reason:message.reason,source:'plugin',...(message.evidence?{evidence:message.evidence}:{})};break;
   case 'SAVE_CAPTURED_SUPPLIER':url='/api/accounts/'+account+'/source-supplier/capture';method='POST';body={productId,name:message.name};break;
   case 'GET_PURCHASE_MAPPING':case 'PUT_PURCHASE_MAPPING':
    url='/api/accounts/'+account+'/procurement-mappings/'+productId;
    if(type==='PUT_PURCHASE_MAPPING'){method='PUT';body={revision:message.revision,mapping:message.mapping}}
    break;
   default:return;
  }
  const scoped=url.startsWith('/api/accounts/');
  if(origin!==location.origin||(scoped&&!/^\d+$/.test(account))||((scoped||type==='GET_WORKSPACE_OFFERS'||type==='RECORD_COLLECT_CLICK')&&!/^\d+$/.test(productId))){
   reply({ok:false,error:'工作台地址或货源标识无效'});return;
  }
  const options={method,credentials:type==='WORKBENCH_USER'?'same-origin':'omit',headers:{},redirect:'error',signal:AbortSignal.timeout(15000)};
  if(!['PLUGIN_LOGIN','WORKBENCH_USER'].includes(type)){
   if(!token){reply({ok:false,status:401,error:'请先登录采购助手'});return}
   options.headers.Authorization='Bearer '+token;
  }
  if(body){options.headers['Content-Type']='application/json';options.body=JSON.stringify(body)}
  fetch(url,options).then(async r=>{
    if(r.status===404){reply({ok:false,status:404,error:'后端未提供此接口或货源不存在，请更新并重启工作台后端后重试'});return}
    const data=await r.json();
    if(!r.ok){reply({ok:false,status:r.status,result:data,error:data.error||'工作台请求失败'});return}
    const result=type==='WORKBENCH_USER'||type==='PLUGIN_SESSION'?{id:data.id,username:data.username}:data;
    reply({ok:true,status:r.status,result});
   }).catch(()=>reply({ok:false,error:'无法连接工作台，请检查地址和网络'}));
  return true;
 });
 chrome.runtime.onConnect?.addListener(port=>{
  if(port.name!=='collect-presence'||port.sender?.id!==chrome.runtime.id)return;
  let socket,closed=false;
  port.onDisconnect.addListener(()=>{closed=true;socket?.close()});
  port.onMessage.addListener(({origin,productId,token})=>{
   if(closed||socket)return;
   if(origin!==location.origin||!/^\d{1,32}$/.test(productId)||!token){port.disconnect();return}
   const url=new URL('/api/workspace/collect-box/offers/'+productId+'/ws',location.origin);
   url.protocol=location.protocol==='https:'?'wss:':'ws:';
   try{socket=new WebSocket(url,['collect-box-v1',token])}catch{port.disconnect();return}
   socket.onmessage=event=>{
    if(closed)return;
    try{port.postMessage(JSON.parse(event.data))}catch{port.disconnect()}
   };
   socket.onclose=()=>{if(!closed)port.disconnect()};
  });
 });
 async function open(event){
  const a=event.target.closest?.('a[data-op-procurement]');if(!a||!event.isTrusted||(event.type==='click'?event.button!==0:event.button!==1))return;
  event.preventDefault();event.stopImmediatePropagation();
  let payload;try{payload=JSON.parse(a.dataset.opProcurement)}catch{state(false,'采购清单无效，请刷新汇总');alert('采购清单无效，请刷新汇总');return}
  if(a.dataset.supplierLease){
   try{
    const account=encodeURIComponent(payload.account),supplier=encodeURIComponent(a.dataset.supplierId);
    const response=await fetch(`/api/accounts/${account}/supplier-locks/${supplier}`,{method:'POST',credentials:'same-origin',headers:{'X-Supplier-Lease':a.dataset.supplierLease}});
    if(!response.ok)throw Error((await response.json()).error||'厂家操作权已结束，请重新开始采购');
   }catch(e){alert(e.message||'无法验证厂家操作权');return}
  }
  chrome.runtime.sendMessage({type:'OPEN_PROCUREMENT',payload}).then(r=>{if(!r?.ok){state(false,r?.error);alert(r?.error||'采购助手未能打开货源')}}).catch(()=>{state(false,'插件已更新，请刷新工作台页面');alert('采购助手已更新，请刷新工作台页面再打开货源')});
 }
 document.addEventListener('click',open,true);document.addEventListener('auxclick',open,true);
 window.addEventListener('focus',refresh);window.addEventListener('op-procurement-check-bridge',refresh);
 void refresh();
})();
