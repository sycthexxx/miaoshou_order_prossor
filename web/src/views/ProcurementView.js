import {procurementSupplierGroups,sourceStatusKey} from '../lib/procurement-suppliers.js';
import {procurementSnapshotGate,procurementStream} from '../lib/procurement-stream.js';
import {useSupplierLeases} from '../lib/supplier-leases.js';
import ProcurementOrderLine from '../components/ProcurementOrderLine.js';
import ProcurementDateField from '../components/ProcurementDateField.js';
import {filterProcurementByOrderDate,procurementOrderRows} from '../lib/procurement-orders.js';
import OrderAmountDialog from '../components/OrderAmountDialog.js';
import {supplierPackingGroup} from '../lib/packing-selection.js';
import {ref,computed,watch,onMounted,onUnmounted} from 'vue/dist/vue.esm-bundler.js';
import {candidateHandoff,offerId,procurementHandoff} from '../lib/procurement-handoff.js';
import {copyText} from '../lib/copy-text.js';
import ProductImage from '../components/ProductImage.js';
import BatchPackingDialog from '../components/BatchPackingDialog.js';
import PackingJobs from '../components/PackingJobs.js';
export default {components:{ProcurementOrderLine,ProcurementDateField,OrderAmountDialog,ProductImage,BatchPackingDialog,PackingJobs},props:['account','accountName','multipleAccounts','shop','api','user'],setup(props){
 const data=ref({groups:[],quantity:0,unresolvedQuantity:0,packages:0}),gifts=ref(false),query=ref(''),loading=ref(false),error=ref('');const loadedAt=ref(''),loadedGifts=ref(false);let serial=0;
 const amountLine=ref(null);
 const dateField=ref('orderedAt'),dateStart=ref(''),dateEnd=ref('');
 const report=computed(()=>filterProcurementByOrderDate(data.value,dateStart.value,dateEnd.value,dateField.value));
 const packingBlock=computed(()=>{
  const count=data.value.unassignedSources;
  return count>0?`还有 ${count} 个货源未指定厂家。请先打开货源同步厂家，或标记货源无效，再提交代打包。`:'';
 });
 const dateActive=computed(()=>Boolean(dateStart.value||dateEnd.value));
 function clearDates(){dateStart.value='';dateEnd.value=''}
 const packingTarget=ref(null),openWithoutList=ref('');
 const choices=ref({}),savingChoices=ref({});
 const packingGroup=computed(()=>{
  const target=packingTarget.value;
  if(!target)return null;
  const groups=report.value.groups.filter(g=>g.sourceStatus?.state!=='invalid');
  if(target.seller)return supplierPackingGroup(target.seller,groups);
  return groups.find(g=>g.key===target.source.key&&(g.supplier?.id||0)===(target.source.supplier?.id||0))
   || {...target.source,variants:[]};
 });
 const {owners,held,pending,ready,acquire,release,recordCandidateSelection}=useSupplierLeases(props,id=>{
  if(Number(id)===0)choices.value={};
  if(packingGroup.value && Number(id)===(packingGroup.value.supplier?.id||0))packingTarget.value=null;
  openWithoutList.value='';
 },message=>error.value=message);
 watch(held,leases=>{
  const confirmed=leases[0]?.candidateSelections;
  for(const [key,choice] of Object.entries(choices.value)){
   if(confirmed?.[key]!==choice.key)delete choices.value[key];
  }
 },{flush:'sync'});
 async function startPurchase(id){
  error.value='';openWithoutList.value='';
  const lease=await acquire(id);
  if(lease && !isSellerExpanded({id}))toggleSeller({id});
  return lease;
 }
 async function openPacking(supplierID,target){
  if(packingBlock.value){window.alert(packingBlock.value);return}
  if(await acquire(supplierID))packingTarget.value=target;
 }
 function packSupplier(seller){return openPacking(seller.id,{seller})}
 function packSource(group){return openPacking(group.supplier?.id||0,{source:group})}
 function closePacking(){packingTarget.value=null}

 watch(()=>props.account,()=>{packingTarget.value=null;amountLine.value=null});
 const copyStates=ref({});
 async function copyTitle(g){const key=sourceStateKey(g);copyStates.value[key]='正在复制…';try{await copyText(g.title);copyStates.value[key]='已复制'}catch{copyStates.value[key]='复制失败，请手动选择标题复制'}}
 const expandedSellers=ref(new Set()),expandedSources=ref(new Set()),panelIds=new Map();let nextPanelId=0;
 const sourceStateKey=g=>`${props.account}:${g.key}`;
 function isCollapsed(g){return !expandedSources.value.has(sourceStateKey(g))}
 function toggleSource(g){const next=new Set(expandedSources.value),key=sourceStateKey(g);next.has(key)?next.delete(key):next.add(key);expandedSources.value=next}
 function isSellerExpanded(seller){return expandedSellers.value.has(seller.id)}
 function toggleSeller(seller){const next=new Set(expandedSellers.value);next.has(seller.id)?next.delete(seller.id):next.add(seller.id);expandedSellers.value=next}
 function sellerPanelId(seller){return `procurement-seller-${props.account}-${seller.id}`}
 function panelId(g){const key=sourceStateKey(g);if(!panelIds.has(key))panelIds.set(key,++nextPanelId);return `procurement-source-${props.account}-${panelIds.get(key)}`}
 function retainSourceState(groups){const sellers=new Set(groups.map(g=>g.supplier?.id||0));expandedSellers.value=new Set([...expandedSellers.value].filter(id=>sellers.has(id)));const keys=new Set(groups.map(sourceStateKey));expandedSources.value=new Set([...expandedSources.value].filter(key=>keys.has(key)));for(const key of panelIds.keys())if(!keys.has(key))panelIds.delete(key)}
 const bridgeReady=ref(''),candidateBridge=ref(false),bridgeError=ref(''),workbenchOrigin=location.origin;
 function bridgeState(){bridgeReady.value=document.documentElement.dataset.opProcurementBridgeReady||'';bridgeError.value=document.documentElement.dataset.opProcurementBridgeError||'';candidateBridge.value=!!bridgeReady.value&&document.documentElement.dataset.opProcurementCandidates==='1';if(bridgeReady.value&&(error.value.startsWith('采购助手未连接')||(candidateBridge.value&&error.value.startsWith('携带本次采购清单需要采购助手')))){error.value='';openWithoutList.value=''}}
 onMounted(()=>{bridgeState();window.addEventListener('op-procurement-bridge-status',bridgeState);window.dispatchEvent(new CustomEvent('op-procurement-check-bridge'))});
 onUnmounted(()=>window.removeEventListener('op-procurement-bridge-status',bridgeState));
 function openSource(event,g,candidate){if(event.button!==0&&event.button!==1)return;if(!handoff(g,candidate))return;event.preventDefault();openWithoutList.value=candidate?.url||g.url;bridgeState();error.value=bridgeError.value||`采购助手未连接 ${workbenchOrigin}。请在当前电脑点击 Chrome 的采购助手图标，设置工作台地址并登录员工账号，再打开货源。`}
 function openCandidate(event,g,candidate){
  if(candidate.source!=='1688'||selectedCandidate(g)?.key!==candidate.key)return;
  if(candidateBridge.value)return openSource(event,g,candidate);
  if(event.button!==0&&event.button!==1)return;
  event.preventDefault();
  openWithoutList.value=candidate.url;
  error.value=bridgeError.value||'携带本次采购清单需要采购助手 0.1.39 或更高版本。请更新并连接插件，然后刷新工作台。';
 }
 const filtered=computed(()=>report.value.groups.filter(g=>JSON.stringify(g).toLowerCase().includes(query.value.toLowerCase())));
 function batchKey(group){
  return JSON.stringify(group.variants.flatMap(v=>v.lines.map(line=>JSON.stringify([line.packageId,line.itemId,v.spec,line.quantity]))).sort());
 }
 let choiceScope=0;
 watch([()=>props.account,()=>props.shop,gifts,query,dateStart,dateEnd,dateField],()=>{
  choiceScope++;choices.value={};
 },{flush:'sync'});
 watch(filtered,groups=>{
  for(const [key,choice] of Object.entries(choices.value)){
   const group=groups.find(item=>item.key===key);
   if(!group?.sourceCandidates?.some(item=>item.key===choice.key)||choice.batch!==batchKey(group))delete choices.value[key];
  }
 },{flush:'sync'});
 function selectedCandidate(g){
  const choice=choices.value[g.key];
  return choice&&choice.leaseId===held.value[0]?.leaseId?g.sourceCandidates?.find(c=>c.key===choice.key):null;
 }
 async function chooseCandidate(g,candidate){
  if(savingChoices.value[g.key]||gifts.value!==loadedGifts.value)return;
  if(candidate.source==='1688'&&offerId(candidate.url)!==candidate.sourceItemId){
   error.value='1688 链接与候选商品号不一致，请核对货源。';return;
  }
  const scope=choiceScope,batch=batchKey(g),account=props.account;
  savingChoices.value[g.key]=true;
  try{
   const lease=await startPurchase(0);
   if(!lease||scope!==choiceScope)return;
   const params=new URLSearchParams({gifts:loadedGifts.value?'1':'0'});
   if(props.shop)params.set('shop',props.shop);
   const confirmed=await props.api(`/accounts/${account}/procurement/candidate-selection?${params}`,{
    method:'POST',headers:{'Content-Type':'application/json'},
    body:JSON.stringify({candidateGroup:g.key,candidateKey:candidate.key,leaseId:lease.leaseId})
   });
   if(account===props.account)recordCandidateSelection(lease.leaseId,g.key,confirmed.candidateKey);
   if(scope!==choiceScope||held.value[0]?.leaseId!==lease.leaseId)return;
   const current=filtered.value.find(row=>row.key===g.key);
   if(!current?.sourceCandidates?.some(item=>item.key===confirmed.candidateKey)||batchKey(current)!==batch){
    error.value='采购需求已更新，请核对后重新选用。';return;
   }
   choices.value[g.key]={key:confirmed.candidateKey,leaseId:lease.leaseId,batch};
  }catch(e){if(scope===choiceScope)error.value=e.message}
  finally{delete savingChoices.value[g.key]}
 }
 const pendingChoiceQuantity=computed(()=>report.value.groups.reduce((total,g)=>total+(g.reason&&!selectedCandidate(g)?g.quantity:0),0));
 const orderDetails=computed(()=>new Map(filtered.value.map(group=>{
  const rows=procurementOrderRows(group);
  let count=0;
  for(const row of rows){
   for(const order of row.orders) order.sequence=++count;
  }
  return [group.key,{rows,count}];
 })));
 const sellerGroups=computed(()=>procurementSupplierGroups(filtered.value));
 const heldOutsideList=computed(()=>{
  const visible=new Set(sellerGroups.value.map(seller=>seller.id));
  return Object.values(held.value).filter(lease=>!visible.has(lease.supplierId));
 });
 const sourceStatusSaving=ref(''),sourceStatusMessage=ref('');
 async function setSourceStatus(g,state){
  const sourceKey=sourceStatusKey(g);if(!sourceKey||sourceStatusSaving.value)return;
  const reason=state==='invalid'?window.prompt('填写货源无效原因（可留空）',g.sourceStatus?.reason||''):'';if(reason===null)return;
  const account=props.account;sourceStatusSaving.value=sourceKey;sourceStatusMessage.value='';
  try{const r=await props.api(`/accounts/${account}/procurement/source-status`,{method:'PUT',headers:{'Content-Type':'application/json'},body:JSON.stringify({sourceKey,state,reason:reason||''})});
   if(account!==props.account)return;sourceStatusMessage.value=r.cacheRefreshed===false?'状态已保存，采购汇总将自动重试更新。':state==='invalid'?'已人工标记货源无效，需求数量保留。':'已人工恢复货源有效。';await load();
  }catch(e){if(account===props.account)sourceStatusMessage.value=e.message}finally{sourceStatusSaving.value=''}
 }
 function canPack(id){return ready.value&&(!owners.value[id]||!!held.value[id])}
 const streamStatus=ref('');let stopStream=()=>{},snapshotGate=null;
 function applySummary(d,account,scopeGifts,gate){
  if(gate!==snapshotGate||!gate(d,account,scopeGifts))return;
  retainSourceState(d.groups);data.value=d;loadedAt.value=d.createdAt;loadedGifts.value=scopeGifts;
 }
 async function load(refreshCache=false){const ticket=++serial,requestedGifts=gifts.value,account=props.account,gate=snapshotGate;loading.value=true;error.value='';try{if(!account){data.value={groups:[],quantity:0,unresolvedQuantity:0,packages:0};return}const params=new URLSearchParams({gifts:requestedGifts?'1':'0'});if(props.shop)params.set('shop',props.shop);if(refreshCache===true)params.set('refresh','1');const d=await props.api(`/accounts/${account}/procurement?${params}`);if(ticket===serial)applySummary(d,account,requestedGifts,gate)}catch(e){if(ticket===serial)error.value=e.message}finally{if(ticket===serial)loading.value=false}}
 watch([()=>props.account,gifts],([account,scopeGifts],previous)=>{
  stopStream();snapshotGate=procurementSnapshotGate(account,scopeGifts);const gate=snapshotGate;
  if(!previous||previous[0]!==account){loadedAt.value='';loadedGifts.value=false;sourceStatusMessage.value='';copyStates.value={};expandedSellers.value=new Set();expandedSources.value=new Set();panelIds.clear();nextPanelId=0;query.value='';dateField.value='orderedAt';clearDates();data.value={groups:[],quantity:0,unresolvedQuantity:0,packages:0}}
  if(account)stopStream=procurementStream({account,shop:props.shop,gifts:scopeGifts,onSnapshot:(d,a,g)=>applySummary(d,a,g,gate),onStatus:message=>{if(gate===snapshotGate)streamStatus.value=message}});
  else{stopStream=()=>{};streamStatus.value=''}
  load();
 },{immediate:true});
 onUnmounted(()=>{serial++;snapshotGate=null;stopStream()});
 function handoff(g,candidate){
  const p=candidate?candidateHandoff(g,candidate,held.value[0]?.leaseId,props.account,loadedAt.value)
   :procurementHandoff(filtered.value.filter(row=>(row.supplier?.id||0)===(g.supplier?.id||0)),g,props.account,loadedAt.value);
  return p?JSON.stringify({...p,accountName:props.accountName,shop:props.shop||'',gifts:loadedGifts.value}):null;
 }
 return{data,packingBlock,sourceStatusKey,sourceStatusSaving,sourceStatusMessage,setSourceStatus,streamStatus,orderDetails,report,dateField,dateStart,dateEnd,dateActive,clearDates,amountLine,packSupplier,packSource,startPurchase,closePacking,owners,held,pending,ready,release,canPack,heldOutsideList,packingGroup,isSellerExpanded,toggleSeller,sellerPanelId,loadedGifts,loadedAt,copyStates,copyTitle,sourceStateKey,isCollapsed,toggleSource,panelId,openSource,openCandidate,bridgeReady,bridgeError,openWithoutList,workbenchOrigin,handoff,candidateBridge,selectedCandidate,chooseCandidate,savingChoices,pendingChoiceQuantity,gifts,query,filtered,sellerGroups,loading,error,load};
},template:`<section class="procurement-view"><h2 v-if="multipleAccounts" class="procurement-account-title">{{accountName}}</h2><div class="toolbar"><input v-model="query" placeholder="搜索货源、商品、规格或包裹号"><label><input type="checkbox" v-model="gifts"> 包含赠品</label><button @click="load(true)" :disabled="loading">{{loading?'正在汇总…':'刷新采购汇总'}}</button>
 <div class="scope-note" role="status">{{streamStatus}}</div><div class="procurement-date-filter" role="group" aria-label="日期筛选">
  <div class="procurement-date-type">
   <select v-model="dateField" aria-label="筛选日期类型">
    <option value="orderedAt">下单日期</option>
    <option value="paidAt">付款日期</option>
   </select>
  </div>
  <div class="procurement-date-range">
   <ProcurementDateField label="开始日期" v-model="dateStart" :max="dateEnd"/>
   <span class="procurement-date-separator" aria-hidden="true">—</span>
   <ProcurementDateField label="结束日期" v-model="dateEnd" :min="dateStart"/>
  </div>
  <strong class="procurement-total">需求件数 {{report.quantity}}</strong>
  <span class="procurement-total">待采购包裹 {{report.packages}}</span>
  <span class="procurement-total">货源待确认件数 {{pendingChoiceQuantity}}</span>
  <button v-if="dateActive" type="button" class="text-button" @click="clearDates">清除日期</button>
 </div>
 </div><p v-if="dateStart&&dateEnd&&dateStart>dateEnd" class="error" role="status">开始日期不能晚于结束日期。</p><details v-if="report.pendingRefundLines?.length" class="error"><summary>{{report.pendingRefundLines.length}} 条商品存在退款信息，但接口未提供退款件数，暂未计入下方需求；请网页采集待处理订单后刷新汇总。</summary><p v-for="line in report.pendingRefundLines" :key="line.packageId+':'+line.itemId">包裹 {{line.packageNo||line.packageId}} · {{line.title}} · 订单数量 {{line.quantity}}</p></details><PackingJobs :key="account" :account="account" :api="api" :inline-tools="multipleAccounts"/><p class="scope-note">卖家从历史订单提取，在订单记录中指定货源与卖家的关系；一个卖家可以对应多个货源产品。同一货源跨店铺合并，规格保留颜色和尺码；请采购前核对货源规格，系统尚无 1688 SKU 映射。</p><div v-if="error" class="error">{{error}} <a v-if="openWithoutList" :href="openWithoutList" target="_blank" rel="noopener noreferrer">仅打开货源（不带采购清单）</a></div><div v-for="lease in heldOutsideList" :key="lease.supplierId" class="supplier-held-outside"><strong>{{lease.supplierName||(lease.supplierId?'厂家 #'+lease.supplierId:'未指定厂家')}}</strong><span class="supplier-operator">{{lease.username}} 正在采购</span><button type="button" class="text-button" :disabled="pending[lease.supplierId]" @click="release(lease.supplierId)">结束采购</button></div><p v-if="sourceStatusMessage" class="scope-note" role="status">{{sourceStatusMessage}}</p><section v-for="(seller,sellerIndex) in sellerGroups" :key="seller.id" :class="['supplier-group',{'invalid-source-group':seller.invalid}]"><h2 class="supplier-heading" :class="{'is-purchasing': !seller.invalid&&owners[seller.id]}"><button type="button" class="supplier-heading-toggle" :aria-expanded="isSellerExpanded(seller)" :aria-controls="sellerPanelId(seller)" @click="toggleSeller(seller)"><span class="supplier-heading-number">{{sellerIndex+1}}.</span><span class="supplier-heading-label">{{seller.invalid?'待处理':'厂家'}}</span><span class="supplier-heading-name">{{seller.name}}</span><span v-if="seller.id>0&&!seller.invalid" class="supplier-historical-count" title="按下单日期统计至昨天"><template v-if="data.historicalPurchased?.[seller.id]==null">正在统计已出件数…</template><template v-else>已购 <strong class="source-quantity">{{data.historicalPurchased[seller.id].toLocaleString('zh-CN')}}</strong> 件</template></span><small>{{seller.products.length}} 个货源 · {{seller.quantity}} 件</small><span class="supplier-toggle-label"><span aria-hidden="true">{{isSellerExpanded(seller)?'▾':'▸'}}</span> {{isSellerExpanded(seller)?'收起':'展开'}}</span></button><small v-if="!seller.invalid&&owners[seller.id]" class="supplier-operator">{{owners[seller.id]}} 正在采购</small><button v-if="!seller.invalid&&held[seller.id]" type="button" class="text-button" :disabled="pending[seller.id]" @click="release(seller.id)">结束采购</button><button v-if="!seller.invalid&&seller.id&&canPack(seller.id)" type="button" :disabled="pending[seller.id]" class="supplier-packing-button" :aria-label="seller.name+' 提交代打包'" @click="packSupplier(seller)">提交代打包</button></h2><div class="supplier-sources" :id="sellerPanelId(seller)" v-show="isSellerExpanded(seller)"><article v-for="g in seller.products" :key="g.key" :class="['purchase-card',{'is-collapsed':isCollapsed(g)}]"><header><div><strong>{{selectedCandidate(g)?'本次已选货源':g.reason?'待确认货源':(g.source.source+' 货源商品 '+g.source.sourceItemId)}}</strong><small v-if="selectedCandidate(g)">{{selectedCandidate(g).source==='yangkeduo'?'拼多多':selectedCandidate(g).source}} · {{selectedCandidate(g).sourceItemId}}</small><small v-else>{{g.reason||(g.supplier?.name||'未指定厂家')}}</small></div><b>共 <span class="source-quantity">{{g.quantity}}</span> 件 · <span class="source-quantity">{{orderDetails.get(g.key).count}}</span> 个订单</b><a v-if="g.url&&held[g.supplier?.id||0]" :href="g.url" :data-supplier-id="g.supplier?.id||0" :data-supplier-lease="held[g.supplier?.id||0].leaseId" :data-op-procurement="handoff(g)" @click="openSource($event,g)" @auxclick="openSource($event,g)" target="_blank" rel="noopener noreferrer">打开货源 ↗</a><button v-else-if="g.url&&ready&&!owners[g.supplier?.id||0]" type="button" class="text-button" :disabled="pending[g.supplier?.id||0]" @click="startPurchase(g.supplier?.id||0)">开始货源采购</button><button v-if="!g.reason&&canPack(g.supplier?.id||0)" type="button" :disabled="pending[g.supplier?.id||0]" @click="packSource(g)">提交代打包</button><button type="button" class="source-collapse-toggle" :aria-expanded="!isCollapsed(g)" :aria-controls="panelId(g)" :aria-label="(isCollapsed(g)?'展开':'收起')+'货源 '+(g.source.sourceItemId||g.title||'待确认货源')" @click="toggleSource(g)"><span aria-hidden="true">{{isCollapsed(g)?'▸':'▾'}}</span>{{isCollapsed(g)?'展开':'收起'}}</button></header><div v-if="sourceStatusKey(g)" class="source-status-info"><span v-if="g.sourceStatus?.state==='invalid'"><strong>原厂家：{{g.supplier?.name||'未指定厂家'}}</strong> · 无效原因：{{g.sourceStatus.reason||'未填写'}}</span><span v-else>货源状态：{{g.sourceStatus?.state==='valid'?'有效':'未确认'}}</span><small v-if="g.sourceStatus?.checkedAt">{{g.sourceStatus.source==='manual'?'人工标记':'插件检查'}} · {{new Date(g.sourceStatus.checkedAt).toLocaleString()}}</small><button type="button" class="text-button" :disabled="!!sourceStatusSaving" @click.stop="setSourceStatus(g,g.sourceStatus?.state==='invalid'?'valid':'invalid')">{{g.sourceStatus?.state==='invalid'?'恢复有效':'标记货源无效'}}</button></div><div :id="panelId(g)" class="purchase-card-content" v-show="!isCollapsed(g)"><div class="purchase-product"><ProductImage :item="g.image"/><div class="purchase-product-info"><div class="purchase-title-row"><strong>{{g.title||'未命名商品'}}</strong><button type="button" class="copy-product-title" :disabled="!g.title||copyStates[sourceStateKey(g)]==='正在复制…'" title="复制完整商品标题" aria-label="复制完整商品标题" @click.stop="copyTitle(g)">复制</button></div><span v-if="copyStates[sourceStateKey(g)]" class="copy-title-feedback" role="status">{{copyStates[sourceStateKey(g)]}}</span>
 <div v-if="g.sourceCandidates?.length" class="purchase-source-links">
  <span>候选货源</span>
  <div v-for="candidate in g.sourceCandidates" :key="candidate.key" class="purchase-candidate">
   <a :href="candidate.url" :data-op-procurement="candidateBridge&&selectedCandidate(g)?.key===candidate.key?handoff(g,candidate):null"
    :data-supplier-id="selectedCandidate(g)?.key===candidate.key?0:null" :data-supplier-lease="selectedCandidate(g)?.key===candidate.key?held[0].leaseId:null"
    @click="openCandidate($event,g,candidate)" @auxclick="openCandidate($event,g,candidate)" target="_blank" rel="noopener noreferrer">{{candidate.source==='yangkeduo'?'拼多多':candidate.source||'货源'}} · {{candidate.sourceItemId}} ↗</a>
   <button type="button" class="candidate-choice" :aria-pressed="selectedCandidate(g)?.key===candidate.key"
    :disabled="gifts!==loadedGifts||savingChoices[g.key]||pending[0]||!canPack(0)||selectedCandidate(g)?.key===candidate.key"
    @click="chooseCandidate(g,candidate)">{{selectedCandidate(g)?.key===candidate.key?'已选用':'本次选用'}}</button>
   <template v-if="selectedCandidate(g)?.key===candidate.key">
    <a v-if="candidate.source==='1688'&&candidateBridge" :href="candidate.url" :data-op-procurement="handoff(g,candidate)"
      data-supplier-id="0" :data-supplier-lease="held[0].leaseId" @click="openSource($event,g,candidate)" @auxclick="openSource($event,g,candidate)" target="_blank" rel="noopener noreferrer">打开货源 ↗</a>
    <small v-else-if="candidate.source==='1688'" role="status">{{bridgeReady?'请更新采购助手至 0.1.39 或更高版本，重新加载插件并刷新工作台。':bridgeError||'请连接采购助手 0.1.39 或更高版本，并登录当前员工账号。'}}</small>
    <a v-else :href="candidate.url" target="_blank" rel="noopener noreferrer">打开货源 ↗</a>
   </template>
  </div>
 </div><details><summary>关联店铺产品（{{g.products.length}}）</summary><p v-for="p in g.products" :key="p">{{p}}</p></details></div></div><table><thead><tr><th>颜色 / 尺码</th><th>采购需求</th><th>订单来源</th></tr></thead><tbody><tr v-for="row in orderDetails.get(g.key).rows" :key="row.key"><td><div v-for="v in row.specs" :key="v.spec" class="purchase-spec"><div v-for="sku in v.skus" :key="sku.itemId" class="procurement-sku"><ProductImage :key="sku.itemId" :item="sku.image||{}"/><strong>{{v.spec}}</strong><small v-if="sku.skuId">SKU {{sku.skuId}}</small></div><small v-if="row.specs.length>1">{{v.quantity}} 件</small></div></td><td><b>{{row.quantity}} 件</b></td><td><div class="purchase-order-shortcuts"><ProcurementOrderLine v-for="order in row.orders" :key="order.key" :order="order" @price="amountLine=$event"/></div></td></tr></tbody></table></div></article></div></section><div v-if="!filtered.length&&!loading&&!error" class="empty">{{dateActive?'所选日期内没有符合条件的采购需求。':'暂无符合条件的采购需求。请先同步待处理订单和店铺产品。'}}</div><OrderAmountDialog v-if="amountLine" :line="amountLine" :account="account" :api="api" @close="amountLine=null"/><BatchPackingDialog v-if="packingGroup" :group="packingGroup" :packing-block="packingBlock" :account="account" :api="api" :gifts="loadedGifts" :lease-id="held[packingGroup.supplier?.id||0]?.leaseId" @close="closePacking"/></section>`};
