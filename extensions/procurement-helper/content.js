(()=>{
 if(globalThis.__opProcurementPanel)return;globalThis.__opProcurementPanel=true;
 const {offerId,comparison,reconcile,quantityTracker,normalize}=OPProcurement,{scan,activeLabels,pageOptions,skuOptionAt,skuImageSources,operatedSpec,fillSkuQuantity}=OPProcurementDOM;
 const currentOffer=offerId(location.href);if(!currentOffer)return;
 let clickFeedback=null,clickMessage='';
 globalThis.OPCollectClick?.observe(async()=>{
  if(offerId(location.href)!==currentOffer)return;
  try{
   const result=await chrome.runtime.sendMessage({type:'RECORD_COLLECT_CLICK',id:crypto.randomUUID()});
   clickMessage=result?.ok?'已记录你的采集点击。':result?.error||'采集点击记录失败。';
  }catch{clickMessage='采集点击记录失败，请检查插件连接。'}
  if(clickFeedback)clickFeedback.textContent=clickMessage;
 });
 let active;
 function query(options={}){
  active?.abort();
  active=new AbortController();
  void render(active.signal,options);
 }
 chrome.runtime.onMessage.addListener((message,sender)=>{
  if(sender.id===chrome.runtime.id&&message?.type==='PLUGIN_SESSION_CHANGED')query();
 });
 window.addEventListener('pagehide',()=>active?.abort());
 window.addEventListener('pageshow',event=>{if(event.persisted)query()});
 query();
 async function render(signal,options){
 const answer=await chrome.runtime.sendMessage({type:'GET_PROCUREMENT',...options}).catch(()=>({ok:false,error:'采购助手连接失效，请刷新货源页后重试'}));
 if(signal.aborted)return;
 const task=answer?.task;
 const host=document.createElement('div');host.id='op-procurement-helper';
 host.style.cssText='position:fixed;right:24px;top:180px;z-index:2147483647';document.documentElement.append(host);
 signal.addEventListener('abort',()=>host.remove(),{once:true});
 const shadow=host.attachShadow({mode:'closed'});
 const style=document.createElement('style');style.textContent=`
 :host{all:initial;font:14px/1.5 system-ui,-apple-system,"Microsoft YaHei",sans-serif;color:#263d48}*{box-sizing:border-box}button,input{font:inherit}button{cursor:pointer}button:focus-visible,input:focus-visible{outline:2px solid #00a7a3;outline-offset:2px}.bubble{border:0;color:#fff;background:#009f9b;box-shadow:0 5px 20px #003f3f35;border-radius:28px;padding:13px 18px;font-weight:650;touch-action:none;cursor:grab}.panel{width:min(380px,calc(100vw - 16px));background:#fff;border:1px solid #dce5e9;border-radius:16px;box-shadow:0 12px 50px #122c4930;overflow:hidden;margin-top:8px}.head{display:flex;align-items:center;justify-content:space-between;padding:14px 16px;background:#f4faf9;cursor:grab;touch-action:none;font-weight:700}.plain{background:none;border:0;color:#62737e;padding:3px 6px}.body{max-height:min(560px,65vh);overflow:auto;padding:14px 16px}.title{font-weight:650;margin:0 0 8px;overflow-wrap:anywhere}.meta,.note{font-size:12px;color:#788791;margin:8px 0;line-height:1.6}.notice{color:#9b5c16;background:#fff7e8;padding:9px 10px;border-radius:8px;font-size:12px}.row{border:1px solid #e3e9ed;border-radius:10px;padding:11px 12px;margin:9px 0;background:white}@keyframes sku-pulse{0%,100%{box-shadow:0 0 0 0 #00aaa000}35%{box-shadow:0 0 0 4px #00aaa078}}.row.flashing{animation:sku-pulse .65s ease-in-out 3}.row.match{background:#edfaf1;border-color:#a8dbb8}.row.over{background:#fff4ec;border-color:#f2c29d}.spec{font-weight:650;word-break:break-word}.sku-titles{flex:1;min-width:0;overflow-wrap:anywhere}.original-spec{font-size:12px;color:#526d8a;line-height:1.5;margin-bottom:4px;overflow-wrap:anywhere}.sku-titles .spec{color:#263d48;overflow-wrap:anywhere}.sku-heading{display:flex;align-items:center;gap:12px}.sku-image{width:72px;height:88px;flex-shrink:0;object-fit:contain;background:#f5f7f8;border-radius:8px;cursor:zoom-in}.sku-empty{width:72px;flex-shrink:0;color:#8b969d;font-size:12px}.image-view{position:fixed;inset:0;background:#122536bb;display:grid;place-items:center;z-index:2;cursor:zoom-out}.image-view img{max-width:85vw;max-height:85vh;object-fit:contain;background:white;border-radius:10px}.numbers{display:flex;justify-content:space-between;margin:7px 0}.status{font-size:12px;color:#75838d}.match .status{color:#218648}.over .status{color:#b25d18}.tools{display:flex;gap:8px;align-items:center;margin-top:8px}.tools button,.footer button{border:1px solid #dbe4e9;background:white;color:#3f636c;border-radius:6px;padding:4px 8px;font-size:12px}.mapping{margin-top:8px;padding:8px;background:#f6f9fa;border-radius:8px}.mapping select{width:100%;margin:5px 0;padding:7px;border:1px solid #dbe4e9;border-radius:6px;background:white;font:inherit}.mapping button{border:1px solid #dbe4e9;background:white;border-radius:6px;padding:5px 8px;margin:4px 5px 4px 0;cursor:pointer}.color-preview{width:42px;height:50px;object-fit:contain;vertical-align:middle}.alias{width:100%;border:1px solid #dbe4e9;border-radius:6px;padding:6px;margin-top:6px}.footer{display:flex;flex-wrap:wrap;align-items:center;gap:10px;padding:12px 16px;border-top:1px solid #edf1f3;font-size:12px}.footer span{flex:1 1 180px;color:#647781}[hidden]{display:none!important}
 .procurement-actions{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:6px}
 .procurement-actions button{width:100%;min-width:0;margin:0;font-size:12px;line-height:1.3}
 .procurement-feedback .note{margin:5px 0 0;line-height:1.4;overflow-wrap:anywhere}
 .procurement-feedback .note:empty,.notice:empty{display:none}
 .choices{display:grid;gap:6px;margin:10px 0}.choices button{border:1px solid #cbdcdd;background:#f4faf9;color:#305960;border-radius:8px;padding:8px 10px;text-align:left}.choices button:disabled{background:#f5f6f7;color:#7b8589;cursor:default}
 .sku-thumb{border:0;padding:0;background:transparent;line-height:0;flex:none}
 .sku-empty{text-align:center;line-height:1.4}
 .row .tools{flex-wrap:wrap}
 .footer .fill-summary{width:100%;margin:0}
 .row[data-mapping]{border-color:#009f9b}
 `;shadow.append(style);
 const make=(tag,cls,text)=>{const el=document.createElement(tag);if(cls)el.className=cls;if(text!==undefined)el.textContent=text;return el};
 const bubble=make('button','bubble','采购清单'),panel=make('section','panel');bubble.title='拖动移动，点击展开采购清单';bubble.setAttribute('aria-expanded','false');panel.hidden=true;
 const head=make('div','head',`待采购商品 · ${chrome.runtime.getManifest().version}`),close=make('button','plain','收起');head.append(close);
 const body=make('div','body'),footer=make('div','footer'),summary=make('span','','等待核对'),rescan=make('button','','重新核对'),resetAll=make('button','','清除核对');footer.append(summary,rescan,resetAll);panel.append(head,body,footer);shadow.append(bubble,panel);
 let dragged=false,expanded=false;
 function clamp(){const r=host.getBoundingClientRect();host.style.left=Math.max(8,Math.min(r.left,innerWidth-r.width-8))+'px';host.style.top=Math.max(8,Math.min(r.top,innerHeight-r.height-8))+'px';host.style.right='auto'}
 function toggle(open){expanded=open;panel.hidden=!open;bubble.setAttribute('aria-expanded',String(open));clamp()}
 bubble.addEventListener('click',()=>{if(!dragged)toggle(!expanded)});close.onclick=()=>toggle(false);
 function drag(handle){handle.addEventListener('pointerdown',e=>{if(e.button!==0||e.target===close)return;const r=host.getBoundingClientRect(),x=e.clientX,y=e.clientY;dragged=false;handle.setPointerCapture(e.pointerId);
  const move=ev=>{if(Math.hypot(ev.clientX-x,ev.clientY-y)>4)dragged=true;if(dragged){host.style.left=r.left+ev.clientX-x+'px';host.style.top=r.top+ev.clientY-y+'px';host.style.right='auto';clamp()}};
  const up=()=>{handle.removeEventListener('pointermove',move);handle.removeEventListener('pointerup',up);handle.removeEventListener('pointercancel',up);if(dragged)void chrome.storage.local.set({position:{left:host.offsetLeft,top:host.offsetTop}})};
  handle.addEventListener('pointermove',move);handle.addEventListener('pointerup',up);handle.addEventListener('pointercancel',up);
 })}drag(bubble);drag(head);window.addEventListener('resize',clamp,{signal});
 const bindingKey='bindings:'+currentOffer;
 const saved=await chrome.storage.local.get(['position',bindingKey]);
 if(signal.aborted)return;
 const legacyBindings=saved[bindingKey];let mappingState=OPMappings.empty(),bindings={};
 if(saved.position){host.style.left=saved.position.left+'px';host.style.top=saved.position.top+'px';host.style.right='auto';clamp()}
 const connectionTools=make('div','tools'),settings=make('button','','插件设置'),retryLookup=make('button','','重新查询');
 settings.onclick=()=>void chrome.runtime.sendMessage({type:'OPEN_PLUGIN_SETTINGS'});
 retryLookup.onclick=()=>query({refresh:true});
 if(typeof chrome.runtime.connect==='function'){
  const status=make('p','notice','正在查询采集记录…'),recent=make('ul','meta'),clicks=make('ul','meta');
  const feedback=make('p','note',clickMessage);
  feedback.setAttribute('aria-live','polite');
  clickFeedback=feedback;
  signal.addEventListener('abort',()=>{if(clickFeedback===feedback)clickFeedback=null},{once:true});
  status.setAttribute('role','status');
  body.append(status,recent,clicks,feedback);
  let port,retry,disabled=false;
  function leave(){
   clearTimeout(retry);
   const previous=port;
   port=null;
   previous?.disconnect();
  }
  function join(){
   leave();
   if(signal.aborted||disabled||document.hidden)return;
   const current=chrome.runtime.connect({name:'collect-presence'});
   port=current;
   current.onMessage.addListener(message=>{
    if(port!==current)return;
    if(message.error){
     disabled=true;
     status.textContent=message.error;
     return;
    }
    const {count,viewers,latest,clicks:clickRows=[]}=message;
    const history=count?'已采集 '+count+' 次':'团队采集箱暂无记录';
    const online=viewers?' · '+viewers+' 位同事正在浏览':'';
    const clicked=clickRows.some(row=>!row.mine&&Date.now()-Date.parse(row.at)<300000);
    const reminder=clicked?' · 同事刚点击采集':'';
    status.textContent=history+online+reminder;
    bubble.textContent=(count?'已采集 '+count+' 次':'采购清单')+online+reminder;
    recent.replaceChildren(...latest.map(row=>make('li','',[row.account,row.owner,row.createdAt,row.publishedShops].filter(Boolean).join(' · '))));
    clicks.replaceChildren(...clickRows.map(row=>make('li','',(row.mine?'你':row.employee)+' · 已点击采集 · '+new Date(row.at).toLocaleString('zh-CN',{timeZone:'Asia/Shanghai'}))));
   });
   current.onDisconnect.addListener(()=>{
    if(port!==current||signal.aborted||disabled)return;
    port=null;
    status.textContent='采集提醒连接中断，正在重连…';
    bubble.textContent='采购清单';
    recent.replaceChildren();
    clicks.replaceChildren();
    if(!document.hidden)retry=setTimeout(join,5000);
   });
  }
  signal.addEventListener('abort',leave,{once:true});
  document.addEventListener('visibilitychange',()=>{
   if(document.hidden)leave();
   else join();
  },{signal});
  join();
 }
 if(!task||task.direct){connectionTools.append(retryLookup,settings);body.append(connectionTools)}
 if(!task){
  body.prepend(make('p','title','关联采购清单'));
  const choices=answer?.choices||[];
  if(choices.length){
   const list=make('div','choices');
   for(const choice of choices){
    const name=choice.name||`妙手账号 #${choice.account}`;
    const button=make('button','',choice.busy?name+' · 正在采购':name);
    button.disabled=!!choice.busy;
    button.onclick=()=>query({account:choice.account});
    list.append(button);
   }
   body.append(make('p','note','选择要核对的妙手账号'),list);
  }else{
   body.append(make('p','notice',answer?.error||answer?.reason||'当前账号没有此货源的采购需求。'));
  }
  footer.hidden=true;toggle(true);return;
 }
 async function taskMessage(message){
  signal.throwIfAborted();
  const reply=await chrome.runtime.sendMessage({...message,taskId:task.taskId,account:task.account});
  signal.throwIfAborted();
  return reply;
 }
 const requiredQuantity=task.variants.reduce((sum,v)=>sum+v.quantity,0);
 if(task.direct)body.append(make('p','meta',`直接查询 · ${task.gifts?'包含':'不含'}赠品`));
 if(task.candidateGroup)body.append(make('p','meta',`本次选用 · 共需 ${requiredQuantity} 件`));
 body.append(make('p','title',task.title),make('p','meta',`货源 ${task.offerId} · ${task.accountName||'妙手账号 #'+task.account} · ${new Date(task.createdAt).toLocaleString()}`));
 const supplierBox=make('div','mapping'),supplierTitle=make('strong','','厂家 / 店铺'),supplierInput=make('input','alias'),supplierStatus=make('p','note','正在读取厂家名称…'),readSupplier=make('button','','重新读取'),saveSupplier=make('button','','回传厂家');
 supplierInput.placeholder='未识别时可手动填写厂家名称';supplierInput.setAttribute('aria-label','厂家或店铺名称');supplierInput.maxLength=120;
 supplierBox.append(supplierTitle,supplierInput,readSupplier,saveSupplier,supplierStatus);body.append(supplierBox);
 let supplierDone=false,supplierBusy=false,supplierEdited=false,supplierCandidate='',supplierStable=0,supplierAttempts=0;
 async function reportSupplier(name){
  if(supplierBusy||offerId(location.href)!==task.offerId)return;
  const cleaned=OPSupplier.cleanName(name);if(!cleaned){supplierStatus.textContent='请输入有效的厂家名称';return}
  supplierBusy=true;saveSupplier.disabled=true;supplierStatus.textContent=`正在回传「${cleaned}」…`;
  try{
   const reply=await taskMessage({type:'REPORT_SUPPLIER',name:cleaned});
   if(!reply?.ok)throw Error(reply?.error||'厂家回传失败');
   supplierStatus.textContent=OPSupplier.supplierResultText(reply.result);
   supplierDone=true;
  }catch(e){supplierStatus.textContent=e.message+'；可确认后点击“回传厂家”重试。';supplierEdited=true}
  finally{supplierBusy=false;saveSupplier.disabled=false}
 }
 function readSupplierPage(auto=false){
  if(offerId(location.href)!==task.offerId||supplierBusy)return;
  const reading=OPSupplier.supplierReading(document,task.offerId),names=reading.automaticName?[reading.automaticName]:reading.names;
  if(names.length!==1){supplierStable=0;supplierCandidate='';if(!supplierEdited)supplierStatus.textContent=names.length?'页面有多个厂家候选，请核对后手动填写回传。':'暂未识别到明确厂家名称，可手动填写，或等待页面加载后重新读取。';return}
  const name=names[0];if(!supplierEdited)supplierInput.value=name;
  if(name===supplierCandidate)supplierStable++;else{supplierCandidate=name;supplierStable=1}
  if(auto&&!supplierEdited&&reading.automaticName===name&&supplierStable>=2)void reportSupplier(name);
  else if(auto&&!supplierEdited&&!reading.automaticName)supplierStatus.textContent='读到页面候选名称，但无法确认属于当前商品，请核对后点击“回传厂家”。';
  else if(!auto){supplierInput.value=name;supplierStatus.textContent='已读取厂家信息，点击“回传厂家”保存。'}
 }
 supplierInput.addEventListener('input',()=>{supplierEdited=true});
 readSupplier.onclick=()=>{supplierEdited=true;readSupplierPage(false)};
 saveSupplier.onclick=()=>{supplierEdited=true;void reportSupplier(supplierInput.value)};
 readSupplierPage(true);
 const supplierTimer=setInterval(()=>{
  if(supplierDone||supplierEdited||supplierAttempts>=20){clearInterval(supplierTimer);return}
  if(!document.hidden){supplierAttempts++;readSupplierPage(true)}
 },2000);
 signal.addEventListener('abort',()=>clearInterval(supplierTimer),{once:true});
 if(Date.now()-(typeof task.createdAt==='number'?task.createdAt:Date.parse(task.createdAt))>86400000)body.append(make('p','notice','这是超过一天的采购快照，请刷新采购汇总并重新打开货源。'));
 const notice=make('p','notice');notice.setAttribute('role','status');body.append(notice);
 let knownSourceStatus=task.sourceStatus;
 const savedSourceText=()=>OPSourceStatus.resultText({sourceStatus:knownSourceStatus});
 const controlsBox=make('div','mapping'),controls=make('div','procurement-actions'),feedback=make('div','procurement-feedback');
 const checkSourceButton=make('button','','检查货源'),sourceStatusText=make('p','note');
 sourceStatusText.setAttribute('role','status');
 function showSourceStatus(text,detail=text){
  sourceStatusText.textContent=text;sourceStatusText.title=detail;
 }
 function sourceLabel(){
  return {valid:'货源有效',invalid:'货源无效',unknown:'货源未确认'}[knownSourceStatus?.state]||'货源未确认';
 }
 showSourceStatus(sourceLabel(),savedSourceText());
 controls.append(checkSourceButton);feedback.append(sourceStatusText);
 controlsBox.append(controls,feedback);body.append(controlsBox);
 let sourceStatusBusy=false,sourceCandidate='',sourceStable=0,sourceAttempts=0,sourceReported='';
 async function checkSource(){
  if(signal.aborted||sourceStatusBusy||offerId(location.href)!==task.offerId)return;
  const reading=OPSourceStatus.inspect(document,task.offerId);
  if(!reading){sourceCandidate='';sourceStable=0;showSourceStatus(sourceLabel(),savedSourceText());return}
  const key=JSON.stringify(reading);sourceStable=key===sourceCandidate?sourceStable+1:1;sourceCandidate=key;
  if(key===sourceReported)return;
  if(sourceStable<2){showSourceStatus('正在确认货源…',reading.reason);return}
  sourceStatusBusy=true;checkSourceButton.disabled=true;showSourceStatus('正在回传货源状态…',reading.reason);
  try{const r=await taskMessage({type:'REPORT_SOURCE_STATUS',...reading});if(!r?.ok)throw Error(r?.error||'货源状态保存失败');sourceReported=key;knownSourceStatus=r.result.sourceStatus;showSourceStatus(r.result.cacheRefreshed===false?'货源已保存，汇总刷新失败':sourceLabel(),OPSourceStatus.resultText(r.result))}
  catch(e){showSourceStatus('货源回传失败：'+e.message)}
  finally{sourceStatusBusy=false;checkSourceButton.disabled=false}
 }
 checkSourceButton.onclick=()=>{sourceReported='';void checkSource();setTimeout(()=>void checkSource(),1500)};
 void checkSource();const sourceStatusTimer=setInterval(()=>{if(++sourceAttempts>20||offerId(location.href)!==task.offerId){clearInterval(sourceStatusTimer);return}void checkSource()},1500);
 signal.addEventListener('abort',()=>clearInterval(sourceStatusTimer),{once:true});
 const rows=new Map(),ledger=new Map(),mappingDrafts=new Set(),colorImages=new Map(),galleryImages=new Map();
 const fillAll=make('button','','一键填入全部'),fillSummary=make('p','note fill-summary');
 fillSummary.hidden=true;fillSummary.setAttribute('role','status');footer.append(fillAll,fillSummary);
 let picking=null,imagesDirty=true,galleryPick=null;
 const mappingStatus=make('p','note'),mappingReload=make('button','','读取映射'),mappingRetry=make('button','','重试保存'),importLegacy=make('button','','导入旧映射');
 mappingStatus.setAttribute('role','status');
 controls.append(mappingReload,mappingRetry,importLegacy);feedback.append(mappingStatus);
 let mappingRevision=null,mappingReady=false,mappingLoading=false,mappingSaving=false,mappingDirty=false,mappingConflict=false,fillingQuantity=false;
 bindings=OPMappings.effective(mappingState,task.variants);
 const hasMapping=spec=>!!(mappingState.skus[spec]||mappingState.colors[OPMappings.colorKey(spec)]);
 let demand=OPMappings.groupDemand(task.variants,bindings,hasMapping);
 function mappingControls(){
  const disabled=!mappingReady||mappingLoading||mappingSaving||mappingConflict||fillingQuantity;
  for(const [spec,item] of rows){
   const target=demand.bySpec.get(spec);
   for(const control of item.mappingControls)control.disabled=disabled;
   item.fillQuantity.hidden=!mappingReady||!target.mapped;
   item.fillQuantity.disabled=disabled||mappingDirty||target.members.some(member=>mappingDrafts.has(member));
  }
  mappingReload.disabled=mappingLoading||mappingSaving||fillingQuantity;
  fillAll.disabled=disabled||mappingDirty||!!mappingDrafts.size||!demand.targets.some(target=>target.mapped);
  mappingReload.textContent=mappingDirty||mappingDrafts.size?'重读（丢弃修改）':'读取映射';
  mappingRetry.hidden=!mappingDirty;mappingRetry.disabled=disabled;
  importLegacy.hidden=!mappingReady||mappingRevision!==0||!legacyBindings||!Object.keys(legacyBindings).length;importLegacy.disabled=disabled;
 }
 function refreshBindings(change,discardDrafts=false){
  if(discardDrafts)mappingDrafts.clear();
  const before=bindings,oldDemand=demand;bindings=OPMappings.effective(mappingState,task.variants);
  demand=OPMappings.groupDemand(task.variants,bindings,hasMapping);
  for(const v of task.variants){
   const scoped=change&&(change.scope==='sku'?change.spec===v.spec:change.color===OPMappings.colorKey(v.spec)&&(!mappingState.skus[v.spec]?.exception||change.reset));
   if(scoped||oldDemand.bySpec.get(v.spec).spec!==demand.bySpec.get(v.spec).spec||!OPMappings.equivalent(before[v.spec]?.alias||v.spec,bindings[v.spec].alias)){
    ledger.delete(oldDemand.bySpec.get(v.spec).spec);ledger.delete(demand.bySpec.get(v.spec).spec);mappingDrafts.delete(v.spec);
   }
  }
  imagesDirty=true;
  for(const item of rows.values())item.refreshMapping();
  last='';update();mappingControls();
 }
 function readMappingResult(result){
  if(!result||!Number.isSafeInteger(result.revision)||result.revision<0||result.mapping?.version!==2)throw Error('采购映射响应异常，请更新工作台后端');
  return result;
 }
 async function loadMappings(){
  if(mappingLoading||mappingSaving)return;
  mappingLoading=true;mappingStatus.textContent='正在读取映射…';mappingControls();
  try{
   const response=await taskMessage({type:'GET_PROCUREMENT_MAPPING'});if(!response?.ok)throw Error(response?.error||'读取采购映射失败');
   const result=readMappingResult(response.result);mappingState=OPMappings.migrate(result.mapping);mappingRevision=result.revision;mappingReady=true;mappingDirty=false;mappingConflict=false;
   refreshBindings(null,true);mappingStatus.textContent=mappingRevision?`已读取映射 · v${mappingRevision}`:'暂无映射';
  }catch(e){mappingReady=false;mappingStatus.textContent=e.message+'。未读取成功前不能保存，避免覆盖服务器配置。'}
  finally{mappingLoading=false;mappingControls()}
 }
 async function saveMappings(){
  if(!mappingReady||mappingLoading||mappingSaving||mappingConflict||!mappingDirty)return;
  mappingSaving=true;mappingStatus.textContent='正在保存映射…';mappingControls();
  try{
   const response=await taskMessage({type:'PUT_PROCUREMENT_MAPPING',revision:mappingRevision,mapping:OPMappings.migrate(mappingState)});
   if(!response?.ok){if(response?.status===409){mappingConflict=true;throw Error('其他电脑已修改此货源映射，请读取服务器最新版本后重新修改')};throw Error(response?.error||'保存采购映射失败')}
   const result=readMappingResult(response.result);mappingState=OPMappings.migrate(result.mapping);mappingRevision=result.revision;mappingDirty=false;
   refreshBindings();mappingStatus.textContent=`映射已保存 · v${mappingRevision}`;
  }catch(e){mappingStatus.textContent=e.message+'。未保存的修改仅在本页生效。'}
  finally{mappingSaving=false;mappingControls()}
 }
 function changeMappings(action){
  if(!mappingReady||mappingLoading||mappingSaving||mappingConflict)return;
  try{const change=action();if(change?.spec)mappingDrafts.delete(change.spec);mappingDirty=true;refreshBindings(change);void saveMappings()}catch(e){mappingStatus.textContent=e.message}
 }
 mappingReload.onclick=()=>{void loadMappings()};mappingRetry.onclick=()=>{void saveMappings()};
 importLegacy.onclick=()=>{if(mappingRevision!==0)return;changeMappings(()=>{mappingState=OPMappings.migrate(legacyBindings);return null})};
 window.addEventListener('focus',()=>{if(mappingReady&&!picking&&!mappingDirty&&!mappingDrafts.size&&!mappingLoading&&!mappingSaving&&!fillingQuantity)void loadMappings()},{signal});
 function stopPicking(message=''){
  if(picking)delete rows.get(picking.spec).row.dataset.mapping;
  picking=null;notice.textContent=message;
 }
 function thumbnail(label,emptyText){
  const box=make('div','sku-empty'),button=make('button','sku-thumb'),img=make('img','sku-image'),empty=make('span','',emptyText);
  button.type='button';button.setAttribute('aria-label','放大'+label);img.alt=label;img.referrerPolicy='no-referrer';img.loading='lazy';
  button.append(img);box.append(button,empty);button.hidden=true;
  button.onclick=()=>{const overlay=make('div','image-view'),large=make('img');large.referrerPolicy='no-referrer';large.src=img.src;large.alt=img.alt;overlay.append(large);overlay.onclick=()=>overlay.remove();shadow.append(overlay)};
  let current='',sources=[],index=0;
  function show(){button.hidden=!sources[index];empty.hidden=!button.hidden;if(sources[index])img.src=sources[index]}
  img.onerror=()=>{index++;show()};
  return {box,set(images=[],placeholder=emptyText){
   empty.textContent=placeholder;
   const key=images.join('\n');if(key===current)return;
   current=key;sources=images;index=0;show();
  }};
 }
 async function fillQuantities(targets,report){
  if(fillingQuantity||offerId(location.href)!==currentOffer)return;
  const requested=bindings;
  const isCurrent=()=>!signal.aborted&&offerId(location.href)===currentOffer&&bindings===requested;
  let filled=0,failed=0;
  fillingQuantity=true;mappingControls();
  try{
   if(task.candidateGroup){
    const reply=await taskMessage({type:'CHECK_PROCUREMENT_TASK'});
    if(!reply?.ok)throw Error(reply?.error||'无法核对本次采购清单，请重新打开货源。');
   }
   for(const v of targets){
    if(!isCurrent())break;
    for(const spec of v.members)rows.get(spec).fillStatus.textContent='';
    report?.(`正在填入 ${filled+failed+1}/${targets.length}`);
    try{
     await fillSkuQuantity(document,demand.targets,requested,v.spec,v.quantity,isCurrent);
     await new Promise(resolve=>setTimeout(resolve,150));
     if(!isCurrent())break;
     if(scan(document,demand.targets,requested).get(v.spec)!==v.quantity){
      throw Error('1688 未保留该数量，请核对库存或手动调整。');
     }
     filled++;
    }catch(error){
     for(const spec of v.members)rows.get(spec).fillStatus.textContent=error.message;
     failed++;
    }
    // Save the reading for this color before moving to another color.
    update();
   }
  }catch(error){
   if(!signal.aborted){
    for(const target of targets)for(const spec of target.members)rows.get(spec).fillStatus.textContent=error.message;
    failed=targets.length;
   }
  }finally{
   fillingQuantity=false;mappingControls();
   report?.(`已填入 ${filled} 个规格 · ${failed} 个未成功 · ${demand.targets.length-targets.length} 个未映射`+
    (filled+failed<targets.length?` · ${targets.length-filled-failed} 个未处理`:''));
  }
 }
 fillAll.onclick=()=>{
  if(fillAll.disabled)return;
  const colorOf=({spec})=>tokensFor(spec)[0]||'';
  const variants=demand.targets.filter(target=>target.mapped).sort((a,b)=>colorOf(a).localeCompare(colorOf(b)));
  fillSummary.hidden=false;
  void fillQuantities(variants,message=>{fillSummary.textContent=message});
 };
 const tokensFor=spec=>OPProcurement.tokens(bindings[spec]?.parts||bindings[spec]?.alias||spec);
 for(const v of task.variants){
  const row=make('div','row'),spec=make('div','spec',OPMappings.aliasFor(mappingState,v.spec)),numbers=make('div','numbers'),required=make('span','',`需 ${v.quantity} 件`),selected=make('b','','已选 —'),status=make('div','status','待核对');numbers.append(required,selected);
  const tools=make('div','tools'),edit=make('button','','规格映射'),clear=make('button','','重置此规格');
  const fillQuantity=make('button','',`填入 ${v.quantity} 件`),fillStatus=make('p','notice');
  fillQuantity.hidden=true;fillStatus.setAttribute('role','status');tools.append(edit,clear,fillQuantity);
  fillQuantity.onclick=()=>{if(!fillQuantity.disabled)void fillQuantities([demand.bySpec.get(v.spec)])};
  const mapping=make('div','mapping');mapping.hidden=true;
  const colorSelect=make('select'),sizeSelect=make('select'),refreshOptions=make('button','','读取页面规格'),applyOptions=make('button','','应用选择'),resetColor=make('button','','重置同色映射'),onlyThis=make('input'),scopeLabel=make('label','note'),hint=make('div','note'),preview=make('img','color-preview');
  onlyThis.type='checkbox';onlyThis.checked=!!mappingState.skus[v.spec]?.exception;scopeLabel.append(onlyThis,document.createTextNode(' 仅此规格例外（不修改同色其他尺码）'));resetColor.hidden=!OPMappings.colorKey(v.spec);preview.hidden=true;preview.referrerPolicy='no-referrer';preview.onerror=()=>{preview.hidden=true};
  colorSelect.setAttribute('aria-label','1688颜色');sizeSelect.setAttribute('aria-label','1688规格');
  const alias=make('input','alias');alias.value=bindings[v.spec]?.alias||v.spec;alias.placeholder='手动填写，例如：酒红色,M';alias.setAttribute('aria-label',v.spec+' 对应的1688规格');
  let choices={colors:[],sizes:[]};
  function fill(select,list,prompt,current){select.replaceChildren();const empty=make('option','',prompt);empty.value='';select.append(empty);for(const item of list){const option=make('option','',item.label);option.value=item.label;select.append(option)}select.value=list.find(x=>OPProcurement.normalize(x.label)===OPProcurement.normalize(current))?.label||''}
  function showPreview(){const image=choices.colors.find(x=>x.label===colorSelect.value)?.image;preview.hidden=!image;if(image)preview.src=image}
  function readOptions(){choices=pageOptions(document);colorSelect.hidden=!choices.colors.length;const parts=bindings[v.spec]?.parts||OPMappings.parts(alias.value);fill(colorSelect,choices.colors,'选择1688颜色',parts[0]);fill(sizeSelect,choices.sizes,'选择1688规格',choices.colors.length?parts[1]:parts.at(-1));showPreview();hint.textContent=`读取到 ${choices.colors.length} 种颜色、${choices.sizes.length} 个当前可见尺码。选择后点击应用；读取不到可手动填写。`}
  function commit(target=alias.value.trim()||v.spec){stopPicking();changeMappings(()=>OPMappings.apply(mappingState,v.spec,target,onlyThis.checked))}
  function refreshMapping(){
   const target=demand.bySpec.get(v.spec),shared=target.members.length>1;
   required.textContent=shared?`本行需 ${v.quantity} 件 · 合计需 ${target.quantity} 件`:`需 ${v.quantity} 件`;
   fillQuantity.textContent=shared?`填入合计 ${target.quantity} 件`:`填入 ${v.quantity} 件`;
   required.title=shared?target.members.join('、'):'';
   spec.textContent=OPMappings.aliasFor(mappingState,v.spec);
   if(mappingDrafts.has(v.spec))return;
   alias.value=bindings[v.spec]?.alias||v.spec;onlyThis.checked=!!mappingState.skus[v.spec]?.exception;const p=bindings[v.spec]?.parts||OPMappings.parts(alias.value);fill(colorSelect,choices.colors,'选择1688颜色',p[0]);fill(sizeSelect,choices.sizes,'选择1688规格',choices.colors.length?p[1]:p.at(-1));showPreview();
  }
  function markDraft(){mappingDrafts.add(v.spec);mappingControls();hint.textContent='当前编辑尚未应用；选择后点击应用，手动输入离开输入框后保存。'}
  alias.addEventListener('input',markDraft);alias.onchange=()=>commit();colorSelect.onchange=()=>{markDraft();showPreview()};sizeSelect.onchange=markDraft;onlyThis.onchange=markDraft;refreshOptions.onclick=readOptions;
  applyOptions.onclick=()=>{if(!sizeSelect.value||(choices.colors.length&&!colorSelect.value)){hint.textContent='请选择页面规格。';return}const scoped=onlyThis.checked;commit([colorSelect.value,sizeSelect.value].filter(Boolean));hint.textContent=scoped?'已应用本页，仅当前规格例外；服务器保存状态见上方。':'已应用本页：颜色同步同色所有尺码，尺码仅当前规格（已有明确例外除外）；服务器保存状态见上方。'};
  mapping.append(refreshOptions,colorSelect,preview,sizeSelect,scopeLabel,applyOptions,resetColor,hint,make('div','note','默认共享同色映射；也可手动填写整规格：'),alias);
  edit.onclick=()=>{
   if(picking?.spec===v.spec){stopPicking();mapping.hidden=true;return}
   stopPicking();
   for(const item of rows.values())item.mapping.hidden=true;
   picking={spec:v.spec,color:''};row.dataset.mapping='';
   mapping.hidden=false;readOptions();
   hint.textContent='点击 1688 页面上的规格标签即可保存，按 Esc 取消。';
  };
  clear.title='取消此规格例外、恢复原尺码，继续使用同色共享颜色';clear.onclick=()=>{stopPicking();changeMappings(()=>OPMappings.reset(mappingState,v.spec))};
  resetColor.title='清除该原颜色全部映射、尺码修改及例外';resetColor.onclick=()=>{stopPicking();changeMappings(()=>({...OPMappings.reset(mappingState,v.spec,true),reset:true}))};
  const heading=make('div','sku-heading'),titles=make('div','sku-titles'),original=make('div','original-spec','原规格：'+v.spec);
  const originalImage=thumbnail('订单 SKU 图','暂无订单图'),mappedImage=thumbnail('1688 SKU 图','待映射');
  originalImage.set(v.images);titles.append(original,spec);heading.append(originalImage.box,titles,mappedImage.box);
  row.append(heading,numbers,status,tools,fillStatus,mapping);body.append(row);
  rows.set(v.spec,{row,selected,status,refreshMapping,mapping,hint,commit,mappedImage,fillQuantity,fillStatus,mappingControls:[edit,alias,colorSelect,sizeSelect,onlyThis,applyOptions,resetColor,clear]});
 }
 document.addEventListener('keydown',e=>{if(e.key==='Escape'&&picking){rows.get(picking.spec).mapping.hidden=true;stopPicking('已取消规格映射。')}},{capture:true,signal});
 document.addEventListener('click',e=>{
  if(!e.isTrusted||e.composedPath().includes(host)||offerId(location.href)!==currentOffer)return;
  const option=skuOptionAt(document,e.target);if(!option)return;
  if(option.kind==='color'){
   const before=pageOptions(document,true).gallery?.image;
   galleryPick=before?{color:normalize(option.label),before,until:Date.now()+3000}:null;
   imagesDirty=true;schedule();
  }
  if(!picking||mappingLoading||mappingSaving||mappingConflict||fillingQuantity)return;
  const item=rows.get(picking.spec);
  if(option.kind==='color'){
   if(option.image)colorImages.set(normalize(option.label),option.image);
   if(option.hasSizes||OPMappings.parts(picking.spec).length>1){
    picking.color=option.label;item.hint.textContent=`已选「${option.label}」，请点击 1688 规格文字。`;return;
   }
  }else if(option.hasColors&&!picking.color&&!option.color){
   item.hint.textContent='请先点击 1688 颜色，再点击规格文字。';return;
  }else if(picking.color&&option.color&&normalize(picking.color)!==normalize(option.color)){
   item.hint.textContent='所选颜色尚未生效，请确认 1688 页面上的颜色后再点规格。';return;
  }
  if(option.kind==='size'){
   e.preventDefault();e.stopImmediatePropagation();
  }
  const target=option.kind==='color'?[option.label]:[option.color||(option.hasColors?picking.color:''),option.label].filter(Boolean);
  item.mapping.hidden=true;item.commit(target);
 },{capture:true,signal});
 function captureGallery(gallery){
  if(gallery?.confirmed){
   galleryImages.set(gallery.color,gallery.image);
   if(galleryPick?.color===gallery.color)galleryPick=null;
  }
  if(!galleryPick||Date.now()>galleryPick.until){galleryPick=null;return}
  if(!gallery||gallery.color!==galleryPick.color||gallery.image===galleryPick.before||gallery.otherColor){
   delete galleryPick.candidate;return;
  }
  // The selected color can update before the gallery replaces the previous image.
  if(galleryPick.candidate!==gallery.image){
   galleryPick.candidate=gallery.image;galleryPick.confirmAt=Date.now()+300;
   return;
  }
  if(Date.now()>=galleryPick.confirmAt){galleryImages.set(gallery.color,gallery.image);galleryPick=null}
 }
 const trackQuantity=quantityTracker();
 let last='',timer;
 function update(){
  if(signal.aborted)return;
  const valid=offerId(location.href)===currentOffer;
  if(valid&&(imagesDirty||galleryPick)){
   imagesDirty=false;
   const {colors,gallery,rowImages}=pageOptions(document,true);captureGallery(gallery);
   for(const {label,image} of [...colors,...rowImages])if(image)colorImages.set(normalize(label),image);
   for(const [spec,{mappedImage}] of rows){
    const mapped=hasMapping(spec);
    const color=normalize((bindings[spec].parts||OPMappings.parts(bindings[spec].alias))[0]||'');
    const image=mapped&&colorImages.get(color);
    const full=mapped&&galleryImages.get(color),fallback=skuImageSources(image);
    mappedImage.set(full?[full,...fallback.filter(url=>url!==full)]:fallback,mapped?'暂无1688图':'待映射');
   }
  }
  const targets=demand.targets,active=activeLabels(document);
  const result=valid?scan(document,targets,bindings):new Map();
  const changes=trackQuantity(result,valid?targets.map(v=>tokensFor(v.spec)[0]).filter(color=>active.has(color)).sort().join('|'):'other-offer');
  if(!document.hidden&&!picking&&!fillingQuantity&&changes.length)focusQuantity(changes[changes.length-1]);
  const checked=reconcile(targets,result,ledger,active,bindings,valid);
  const signature=JSON.stringify([...checked]);if(signature===last)return;last=signature;
  let matches=0;
  for(const target of targets){
   const {quantity:n,cached}=checked.get(target.spec),state=comparison(target.quantity,n);
   if(state.kind==='match')matches++;
   for(const member of target.members){
    const r=rows.get(member);
    r.row.className='row '+state.kind+(r.row.classList.contains('flashing')?' flashing':'');
    r.selected.textContent=(target.members.length>1?'合计已选 ':'已选 ')+(n??'—');
    r.status.textContent=state.text+(cached?' · 已核对（其他颜色）':'');
   }
  }
  summary.textContent=valid?`${matches}/${targets.length} 个规格数量一致 · 共需 ${requiredQuantity} 件`:'已切换货源，请重新从采购汇总打开';bubble.textContent=`采购清单 ${matches}/${targets.length}`;
 }
 function schedule(){clearTimeout(timer);timer=setTimeout(update,150)}
 rescan.onclick=()=>{last='';update()};
 resetAll.onclick=()=>{ledger.clear();last='';update()};
 document.addEventListener('visibilitychange',()=>{if(!document.hidden)update()},{signal});
 window.addEventListener('focus',update,{signal});
 let flashTimer,flashedRow;
 function focusQuantity(spec){
  // Trigger on interaction, independently of quantity value or comparison.
   if(offerId(location.href)!==currentOffer)return;
   toggle(true);
   const row=rows.get(spec)?.row;if(!row)return;
   // Scroll only this panel, including when the merchant used an icon button
   // or replaced its quantity input during a React render.
   const r=row.getBoundingClientRect(),b=body.getBoundingClientRect();
   body.scrollBy({top:r.top-b.top-(b.height-Math.min(r.height,b.height))/2,behavior:'smooth'});
   clearTimeout(flashTimer);flashedRow?.classList.remove('flashing');
   row.classList.remove('flashing');void row.offsetWidth;row.classList.add('flashing');flashedRow=row;
   flashTimer=setTimeout(()=>row.classList.remove('flashing'),2000);
 }
 function followQuantity(event){
  if(event.composedPath().includes(host)||picking||!event.isTrusted)return;
  const spec=operatedSpec(document,event.target,demand.targets,bindings);
  if(spec)focusQuantity(spec);
  // A DOM value change is the fallback for unlabelled/custom +/- controls.
  schedule();
 }
 document.addEventListener('pointerdown',followQuantity,{capture:true,signal});
 document.addEventListener('input',followQuantity,{capture:true,signal});
 document.addEventListener('change',followQuantity,{capture:true,signal});
 document.addEventListener('click',followQuantity,{capture:true,signal});
 document.addEventListener('input',schedule,{capture:true,signal});document.addEventListener('change',schedule,{capture:true,signal});document.addEventListener('click',schedule,{capture:true,signal});
 const observer=new MutationObserver(()=>{imagesDirty=true;schedule()});observer.observe(document.body,{subtree:true,childList:true,attributes:true,characterData:true});
 document.addEventListener('load',e=>{if(e.target.tagName==='IMG'){imagesDirty=true;schedule()}},{capture:true,signal});
 // Some frameworks update input.value without a DOM mutation or input event.
 const poll=setInterval(()=>{if(!document.hidden)update()},800);
 signal.addEventListener('abort',()=>{clearInterval(poll);clearTimeout(timer);clearTimeout(flashTimer);observer.disconnect()},{once:true});
 update();toggle(true);mappingControls();void loadMappings();
 }
})();
