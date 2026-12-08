import CollectBoxView from './views/CollectBoxView.js';
import HostMetrics from './components/HostMetrics.js';
import PluginDownload from './components/PluginDownload.js';
import SessionGate from './components/SessionGate.js';
import UsersView from './views/UsersView.js';
import RolesView from './views/RolesView.js';
import ShopsView from './views/ShopsView.js';
import DailySalesView from './views/DailySalesView.js';
import GMVNotificationsView from './views/GMVNotificationsView.js';
import OrderSyncNotifications from './components/OrderSyncNotifications.js';
import OrderSyncControls from './components/OrderSyncControls.js';
import {createAccountStatusFeed} from './lib/order-sync-batch.js';
import {createApp,ref,shallowRef,provide,computed,watch,onMounted,onUnmounted} from 'vue/dist/vue.esm-bundler.js';
import NonShopCostsView from './views/NonShopCostsView.js';
import ShopOperationsView from './views/ShopOperationsView.js';
import CostNamesView from './views/CostNamesView.js';
import SettlementTaxView from './views/SettlementTaxView.js';
import ProductPricingView from './views/ProductPricingView.js';
import SettlementAnalysisView from './views/SettlementAnalysisView.js';
import SettlementsView from './views/SettlementsView.js';
import SettlementImport from './components/SettlementImport.js';
import ShipmentStatsView from './views/ShipmentStatsView.js';
import ShippedSummaryView from './views/ShippedSummaryView.js';
import TasksView from './views/TasksView.js';
import OrdersView from './views/OrdersView.js';
import AccountsView,{accountSections} from './views/AccountsView.js';
import ArchivesView from './views/ArchivesView.js';
import ProcurementView from './views/ProcurementView.js';
import SuppliersView from './views/SuppliersView.js';
import ProductsView from './views/ProductsView.js';
import './style.css';
import './controls.css';
import './session.css';
const Workspace={props:['user','api','sessionBusy'],emits:['logout'],components:{PluginDownload,CollectBoxView,SettlementTaxView,ProductPricingView,ShopOperationsView,NonShopCostsView,CostNamesView,SettlementAnalysisView,SettlementsView,SettlementImport,HostMetrics,UsersView,RolesView,ShopsView,DailySalesView,GMVNotificationsView,OrderSyncNotifications,OrderSyncControls,ShipmentStatsView,ShippedSummaryView,TasksView,OrdersView,AccountsView,ArchivesView,ProcurementView,ProductsView,SuppliersView},setup(props){
 provide('order-notice-host',shallowRef(null));
 const api=props.api;
 const home='daily-sales';
 const menuItems=[
  {id:home,label:'销售 GMV',icon:'▥'},
  {id:'order-processing',label:'订单处理',icon:'▤',children:[
   {id:'products',label:'店铺产品',icon:'▧'},
   {id:'collect-box',label:'采集箱同步',icon:'▤',anyOf:['products','accounts']},
   {id:'procurement',label:'采购汇总',icon:'▦'},
   {id:'shipped-summary',label:'已出货汇总',icon:'▤'},
   {id:'tasks',label:'任务管理',icon:'☷'},
   {id:'orders',label:'订单记录',icon:'▤'}
  ]},
  {id:'analytics',label:'数据分析',icon:'▥',children:[
   {id:'suppliers',label:'采购卖家',icon:'♧'},
   {id:'shipment-stats',label:'销售数据分析',icon:'▥'},
   {id:'settlement-import',label:'账单导入与汇总',icon:'▤',anyOf:['settlements','settlement-import']},
   {id:'settlements',label:'回款明细',icon:'▤'},
   {id:'settlement-analysis',label:'回款分析',icon:'▥',permission:'settlements'},
   {id:'product-pricing',label:'商品定价',icon:'▥',permission:'settlements'},
   {id:'settlement-tax',label:'结算税费',icon:'▤',permission:'settlements'},
   {id:'settlement-freight',label:'结算运费',icon:'▤',permission:'settlements'}
  ]},
  {id:'finance',label:'财务数据',icon:'▤',children:[
   {id:'shop-operations',label:'店铺运营成本',icon:'▥',requires:['costs','daily-sales','settlements']},
   {id:'non-shop-costs',label:'非店铺运营成本',icon:'▤',adminOnly:true},
   {id:'cost-names',label:'成本名称管理',icon:'▤',permission:'costs'}
  ]},
  {id:'system-settings',label:'系统设置',icon:'▣',children:[
   {id:'accounts',label:'妙手账号管理',icon:'▣'},
   {id:'shops',label:'店铺列表',icon:'▤'},
   {id:'users',label:'用户管理',icon:'♙'},
   {id:'roles',label:'权限管理',icon:'▣'},
   {id:'gmv-notifications',label:'飞书通知',icon:'♧'},
   {id:'archives',label:'原始响应',icon:'▥'}
  ]}
 ];
 const can=permission=>props.user.isAdmin||!!props.user.permissions?.includes(permission);
 provide('hasPermission',can);
 const menu=computed(()=>menuItems.flatMap(item=>{
  if(!item.children)return can(item.id)?[item]:[];
  const children=item.children.filter(page=>{
   if(page.adminOnly)return props.user.isAdmin;
   if(page.id==='accounts')return accountSections.some(section=>can(section.permission));
   if(page.requires)return page.requires.every(can);
   if(page.anyOf)return page.anyOf.some(can);
   return can(page.permission||page.id);
  });
  return children.length?[{...item,children}]:[];
 }));
 const menuPages=computed(()=>menu.value.flatMap(item=>item.children??[item]));
 const expandedMenu=ref('');
 const orderDataRevisions=shallowRef({});
 const salesRevisions=shallowRef({});
 const settlementRevisions=shallowRef({}),settlementStatsRevision=ref(0),settlementLedgerRevision=ref(0);
 function recordSettlementRevision(account){settlementRevisions.value={...settlementRevisions.value,[account]:(settlementRevisions.value[account]||0)+1}}
 function recordSalesRevision(account,revision){salesRevisions.value={...salesRevisions.value,[account]:revision}}
 const dailySalesSection=ref('trend'),settlementOrder=ref(''),settlementFilters=ref('');
 const paidDate=ref(''),salesStatus=ref(''),salesOrderCount=ref(null);
 const shops=ref([]),selectedShop=ref(''),linkedOrderShops=ref(null);
 const shopKey=(account,shop)=>JSON.stringify([account,shop]);
 const managedAccounts=ref([]);
 const route=ref(''),accountSection=ref('browsers'),accounts=ref([]),linkedTaskAccount=ref(''),name=ref(''),error=ref(''),busy=ref(''),states=ref({}),archives=ref({}),orders=ref([]),total=ref(0),page=ref(1),query=ref(''),orderStatus=ref('waitProcess'),purchaseTab=ref('waitPurchase'),orderCounts=ref({}),loading=ref(false);let timer;let serial=0;let refreshVersion=0,accountsVersion=0;
 const statusErrors=ref({});
 const showSyncControls=computed(()=>can('sync')&&['orders','procurement','tasks','products'].includes(route.value));
 const statusFeed=createAccountStatusFeed(api,{
  update(id,state){states.value[id]=state;delete statusErrors.value[id]},
  failed(id,e){statusErrors.value[id]=e.message;states.value[id]={state:'unavailable',browserMode:e.browserMode,error:e.message}},
  remove(id){delete states.value[id];delete statusErrors.value[id]}
 });
 const managementStatus=computed(()=>route.value==='accounts'&&accountSection.value==='browsers'&&can('accounts'));
 const statusAccounts=computed(()=>{
  if(managementStatus.value)return props.user.isAdmin?accounts.value:managedAccounts.value;
  const notes=route.value==='accounts'&&accountSection.value==='notifications'&&can('order-notifications');
  return notes||showSyncControls.value||can('sync')&&can('orders')?accounts.value:[];
 });
 watch([managementStatus,()=>JSON.stringify(statusAccounts.value.map(a=>a.id))],
  ()=>statusFeed.setTargets(statusAccounts.value.map(a=>a.id),managementStatus.value),{immediate:true});
 const current=computed(()=>menuPages.value.find(m=>m.id===route.value));
 const currentGroup=computed(()=>menu.value.find(item=>item.children?.includes(current.value)));
 const settlementShopGroup=computed(()=>new URLSearchParams(settlementFilters.value).has('shops'));
 const shopView=computed(()=>['orders','products','procurement','settlements','settlement-analysis','settlement-tax','settlement-freight'].includes(route.value)||(route.value==='settlement-import'&&can('settlements')));
 const shopScope=computed(()=>{
  const [account='',shop='']=selectedShop.value&&selectedShop.value!=='linked-shops'?JSON.parse(selectedShop.value):[];
  return {account,shop};
 });
 const linkedShopRefs=computed(()=>{
  try{
   const refs=JSON.parse(linkedOrderShops.value);
   return Array.isArray(refs)?refs.filter(shop=>shop?.accountId&&shop?.shopId):[];
  }catch{return []}
 });
 const scopeAccounts=computed(()=>accounts.value.filter(account=>linkedOrderShops.value!==null
  ?linkedShopRefs.value.some(shop=>shop.accountId===account.id)
  :!shopScope.value.account||account.id===shopScope.value.account));
 const taskAccounts=computed(()=>{
  const focused=accounts.value.find(account=>account.id===linkedTaskAccount.value);
  return focused?[focused,...accounts.value.filter(account=>account!==focused)]:accounts.value;
 });
 const shopCatalog=computed(()=>new Map(shops.value.map(shop=>[shopKey(shop.accountId,shop.shopId),shop])));
 function shopLabel(account,id,original){
  const shop=shopCatalog.value.get(shopKey(String(account),String(id)));
  const name=shop?.name||original;
  const alias=shop?.alias;
  if(original!==undefined&&alias&&name&&alias!==name)return alias+'（'+name+'）';
  return alias||name||(shop?'店铺 '+shop.shopId:undefined);
 }

 const labels={unavailable:'浏览器服务不可用',closed:'浏览器已关闭',opening:'正在打开浏览器',waiting_login:'等待登录 / 验证',verified:'订单读取已验证',archive_error:'原始响应保存失败'};
 async function loadOrders(){
  if(!accounts.value.length)return;
  const ticket=++serial,status=orderStatus.value,purchase=status==='waitProcess'?purchaseTab.value:'';
  const params=new URLSearchParams({page:page.value,status,purchaseTab:purchase,q:query.value,paidDate:paidDate.value,salesStatus:salesStatus.value,...shopScope.value});
  if(linkedOrderShops.value!==null)params.set('shops',linkedOrderShops.value);
  loading.value=true;
  try{
   const data=await api(`/workspace/orders?${params}`);
   if(ticket!==serial)return;
   if(data.status!==status||!data.counts||data.purchaseTab!==purchase||((paidDate.value||salesStatus.value)&&!Number.isInteger(data.salesOrderCount))){
    throw new Error('订单筛选需要更新后端：请重启工作台');
   }
   orders.value=data.items;total.value=data.total;orderCounts.value=data.counts;salesOrderCount.value=data.salesOrderCount??null;
  }finally{if(ticket===serial)loading.value=false}
 }
 async function ordersChanged(account){
  if(route.value!=='orders'||!scopeAccounts.value.some(a=>a.id===account))return;
  try{await loadOrders()}catch(e){error.value=e.message}
 }
 function orderDataChanged(account){
  if(route.value==='orders'){void ordersChanged(account);return}
  if(route.value==='shipped-summary'){
   orderDataRevisions.value={...orderDataRevisions.value,[account]:(orderDataRevisions.value[account]??0)+1};
  }
 }
 function resetOrderData(){
  ++serial;orders.value=[];total.value=0;salesOrderCount.value=null;page.value=1;query.value='';orderStatus.value='waitProcess';purchaseTab.value='waitPurchase';orderCounts.value={};loading.value=false;
 }
 async function loadAccounts(){
  const ticket=++accountsVersion;
  const list=await api('/accounts');
  if(ticket!==accountsVersion)return false;
  const allowed=new Set(list.map(a=>a.id));
  const changed=accounts.value.length!==allowed.size||accounts.value.some(account=>!allowed.has(account.id));
  accounts.value=list;
  if(shopScope.value.account&&!allowed.has(shopScope.value.account)){
   selectedShop.value='';
   return true;
  }
  if(changed&&!list.length)resetOrderData();
  return changed;
 }
 async function refresh(){
  const version=++refreshVersion;
  try{
   await loadAccounts();
   if(version!==refreshVersion)return;
   if(shopView.value||route.value==='settlement-import'){
    const catalog=await api('/workspace/shops');
    if(version!==refreshVersion)return;
    shops.value=catalog;
    if(shopScope.value.shop&&!catalog.some(s=>s.shopId===shopScope.value.shop&&s.accountId===shopScope.value.account))selectedShop.value='';
    if(route.value==='orders')await loadOrders();
   }else if(route.value==='archives'){
    const results=await Promise.all(accounts.value.map(async account=>{
     try{return [account.id,{items:await api(`/accounts/${account.id}/archives`)}]}
     catch(e){return [account.id,{error:e.message}]}
    }));
    if(version===refreshVersion)archives.value=Object.fromEntries(results);
   }else if(managementStatus.value){
    const list=props.user.isAdmin?accounts.value:await api('/accounts?management=1');
    if(version===refreshVersion)managedAccounts.value=list;
   }
   if(version===refreshVersion)error.value='';
  }catch(e){if(version===refreshVersion)error.value=e.message}
 }
 let pollingStatus=false;
 async function poll(){
  if(route.value!=='orders'){await refresh();return}
  if(pollingStatus)return;
  pollingStatus=true;
  try{
   const changed=await loadAccounts();
   if(changed)await refresh();
  }catch(e){error.value=e.message}finally{pollingStatus=false}
 }
 function readRoute(){
  const [path,queryString]=location.hash.replace('#/','').split('?');
  const [id,section]=path.split('/');
  const accountSubroute=id==='accounts'&&accountSections.some(item=>item.id!=='browsers'&&item.id===section)&&path===id+'/'+section;
  const salesHistory=path==='daily-sales/history';
  const accessible=menuPages.value.some(m=>m.id===id);
  const valid=accessible&&(path===id||accountSubroute||salesHistory);
  route.value=accessible&&(valid||id==='accounts')?id:(menuPages.value[0]?.id||'no-access');
  expandedMenu.value=currentGroup.value?.id??'';
  if(route.value==='accounts'){
   const requested=accountSubroute?section:'browsers';
   const available=accountSections.filter(item=>can(item.permission));
   const active=available.find(item=>item.id===requested)||available[0];
   accountSection.value=active.id;
   if(!valid||active.id!==requested)history.replaceState(null,'',active.href);
  }
  dailySalesSection.value=salesHistory?'history':'trend';
  const params=new URLSearchParams(queryString);
  linkedTaskAccount.value=route.value==='tasks'?params.get('account')||'':'';
  if(route.value!=='orders'&&linkedOrderShops.value!==null){
   linkedOrderShops.value=null;
   selectedShop.value='';
  }
  settlementOrder.value=route.value==='settlements'?params.get('order')||'':'';
  settlementFilters.value=route.value==='settlements'
   ?new URLSearchParams([...params].filter(([key])=>['negative','currency','dateBy','from','to','orderMonth','shops'].includes(key))).toString():'';
  if(route.value==='settlements'&&params.has('account'))selectedShop.value=shopKey(params.get('account'),params.get('shop')||'');
  else if(route.value==='settlements'&&(params.get('negative')==='1'||params.has('orderMonth')))selectedShop.value='';
  if(route.value==='orders'){
   const wasFiltered=paidDate.value||salesStatus.value||linkedOrderShops.value!==null;
   linkedOrderShops.value=params.get('shops');
   paidDate.value=params.get('paidDate')||'';
   salesStatus.value=params.get('salesStatus')||'';
   const linkedAccount=params.get('account');
   if(linkedOrderShops.value!==null)selectedShop.value='linked-shops';
   else if(linkedAccount)selectedShop.value=shopKey(linkedAccount,params.get('shop')||'');
   else if(selectedShop.value==='linked-shops'||paidDate.value||salesStatus.value||shopScope.value.account&&!shopScope.value.shop)selectedShop.value='';
   if(wasFiltered||paidDate.value||salesStatus.value||linkedAccount||linkedOrderShops.value!==null){
    resetOrderData();
    if(paidDate.value||salesStatus.value||params.get('status')==='all')orderStatus.value='all';
    query.value=params.get('q')||'';
   }
  }
  if(!valid&&route.value!=='accounts'&&path!==route.value)history.replaceState(null,'','#/'+route.value);
  refresh();
 }
 function saveOrderQuery(){
  const params=new URLSearchParams();
  if(linkedOrderShops.value!==null)params.set('shops',linkedOrderShops.value);
  if(shopScope.value.account)params.set('account',shopScope.value.account);
  if(shopScope.value.shop)params.set('shop',shopScope.value.shop);
  if(paidDate.value||salesStatus.value){
   if(paidDate.value)params.set('paidDate',paidDate.value);
   if(salesStatus.value)params.set('salesStatus',salesStatus.value);
   if(query.value)params.set('q',query.value);
  }
  const hash='#/orders'+(params.size?'?'+params:'');
  if(location.hash!==hash)history.replaceState(null,'',hash);
 }
 async function selectShop(){
  if(selectedShop.value!=='linked-shops')linkedOrderShops.value=null;
  ++serial;orders.value=[];total.value=0;page.value=1;orderCounts.value={};salesOrderCount.value=null;
  if(route.value==='settlements'||route.value==='settlement-import'){
   settlementOrder.value='';
   const filters=new URLSearchParams(settlementFilters.value);
   if(route.value==='settlements'&&filters.size){
    filters.delete('shops');
    settlementFilters.value=filters.toString();
    for(const [name,value] of Object.entries(shopScope.value))if(value)filters.set(name,value);
   }
   history.replaceState(null,'','#/'+route.value+(filters.size?'?'+filters:''));
  }
  if(route.value==='orders'){saveOrderQuery();try{await loadOrders();error.value=''}catch(e){error.value=e.message}}
 }
 async function add(){busy.value='add';error.value='';try{await api('/accounts',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({name:name.value})});name.value='';await refresh()}catch(e){error.value=e.message}finally{busy.value=''}}
 function accountRenamed(id,name){
  ++accountsVersion;
  accounts.value=accounts.value.map(account=>account.id===id?{...account,name}:account);
  managedAccounts.value=managedAccounts.value.map(account=>account.id===id?{...account,name}:account);
 }
 async function removeAccount(a){
  if(busy.value||!window.confirm('删除妙手账户「'+a.name+'」？分配给用户的访问权限也会移除。'))return;
  busy.value=a.id;error.value='';
  try{await api('/accounts/'+a.id,{method:'DELETE'});await refresh()}catch(e){error.value=e.message}finally{busy.value=''}
 }
 async function action(a,kind,onResult){busy.value=a.id;error.value='';try{await statusFeed.mutate(a.id,request=>request('/accounts/'+encodeURIComponent(a.id)+'/'+kind,{method:'POST'}));onResult?.(true)}catch(e){error.value=e.message;onResult?.(false,e.message)}finally{busy.value=''}}
 async function search(filters){
  const scoped=filters.paidDate||filters.salesStatus;
  if(scoped&&(paidDate.value!==filters.paidDate||salesStatus.value!==filters.salesStatus))orderStatus.value='all';
  paidDate.value=filters.paidDate;salesStatus.value=filters.salesStatus;
  page.value=1;
  saveOrderQuery();
  try{await loadOrders();error.value=''}catch(e){error.value=e.message}
 }
 async function filterOrders(status,purchase='waitPurchase'){orderStatus.value=status;purchaseTab.value=purchase;page.value=1;orders.value=[];total.value=0;try{await loadOrders();error.value=''}catch(e){error.value=e.message}}
 async function turn(n){page.value+=n;try{await loadOrders()}catch(e){error.value=e.message}}
 onMounted(()=>{readRoute();window.addEventListener('hashchange',readRoute);timer=setInterval(()=>{statusFeed.poll();void poll()},5000)});onUnmounted(()=>{clearInterval(timer);++refreshVersion;++accountsVersion;statusFeed.setTargets([]);window.removeEventListener('hashchange',readRoute)});
 return{api,can,menuItems,accountSections,settlementOrder,settlementFilters,settlementShopGroup,settlementRevisions,settlementStatsRevision,settlementLedgerRevision,recordSettlementRevision,statusFeed,statusErrors,showSyncControls,menu,expandedMenu,shops,selectedShop,linkedOrderShops,linkedShopRefs,shopKey,shopScope,scopeAccounts,shopLabel,shopView,selectShop,route,accountSection,managedAccounts,dailySalesSection,current,currentGroup,accounts,taskAccounts,name,error,busy,states,archives,orders,total,page,query,paidDate,salesStatus,salesOrderCount,orderStatus,purchaseTab,orderCounts,filterOrders,ordersChanged,orderDataChanged,orderDataRevisions,salesRevisions,recordSalesRevision,loading,labels,add,removeAccount,accountRenamed,action,search,turn,refresh};
},template:`<div class="app-shell"><OrderSyncNotifications v-if="can('orders')||can('daily-sales')||can('shipped-summary')||can('settlement-import')||can('settlements')" :accounts="accounts" :states="states" @orders-changed="ordersChanged" @order-data-changed="orderDataChanged" @sales-revision="recordSalesRevision" @settlement-revision="recordSettlementRevision" @settlement-stats-revision="settlementStatsRevision++" @settlement-ledger-revision="settlementLedgerRevision++"/><aside class="sidebar"><div class="brand"><div class="brand-mark">OP</div><div><strong>订单工作台</strong><small>Order Processor</small></div></div><div class="nav-caption">工作空间</div><nav aria-label="主菜单">
 <div v-for="item in menu" :key="item.id">
  <button v-if="item.children" class="nav-group-toggle" type="button" :class="{'current-group':currentGroup===item}" :aria-expanded="expandedMenu===item.id" :aria-controls="'nav-'+item.id" @click="expandedMenu=expandedMenu===item.id?'':item.id">
   <span class="nav-icon" aria-hidden="true">{{item.icon}}</span>{{item.label}}<span class="nav-chevron" aria-hidden="true"></span>
  </button>
  <div v-show="!item.children||expandedMenu===item.id" :id="item.children?'nav-'+item.id:undefined" :class="{'nav-children':item.children}">
   <a v-for="m in item.children??[item]" :key="m.id" :href="'#/'+m.id" :class="{active:route===m.id}" :aria-current="route===m.id?'page':undefined">
    <span class="nav-icon" aria-hidden="true">{{m.icon}}</span>{{m.label}}<span v-if="route===m.id" class="nav-indicator" aria-hidden="true"></span>
   </a>
  </div>
 </div>
</nav></aside>
<div class="workspace" :class="{'orders-workspace':route==='orders'}"><header class="topbar"><div class="breadcrumb">工作空间 <span>/</span> <template v-if="currentGroup">{{currentGroup.label}} <span>/</span> </template><b>{{current?.label||'权限'}}</b></div><div class="topbar-actions"><div v-if="shopView" class="account-picker"><label for="shop-select">店铺</label><select id="shop-select" v-model="selectedShop" @change="selectShop"><option value="">{{route==='settlements'&&settlementShopGroup?'此组店铺':'全部授权店铺'}}</option><option v-if="linkedOrderShops!==null" value="linked-shops">GMV 对应店铺（{{linkedShopRefs.length}} 家）</option><option v-if="shopScope.account&&!shopScope.shop" :value="selectedShop">{{accounts.find(a=>a.id===shopScope.account)?.name||shopScope.account}} · 全部店铺</option><option v-for="shop in shops" :key="shopKey(shop.accountId,shop.shopId)" :value="shopKey(shop.accountId,shop.shopId)">{{shop.alias||shop.name||'店铺 '+shop.shopId}}</option></select></div><HostMetrics v-if="can('host-metrics')"/><PluginDownload :api="api" :is-admin="user.isAdmin"/><div class="session-user"><strong :title="user.username">{{user.username}}</strong><button class="secondary" type="button" :disabled="sessionBusy" @click="$emit('logout')">退出登录</button></div></div></header><main><div v-if="route==='no-access'" class="empty">当前角色尚未分配可访问的页面，请联系管理员。</div><div v-else-if="!accounts.length && !['accounts','shops','users','roles','daily-sales','gmv-notifications','cost-names','shop-operations','non-shop-costs','product-pricing'].includes(route)" class="empty">{{user.isAdmin?'请先在妙手账号管理添加账户。':'暂无已分配的店铺，请联系管理员。'}}<p v-if="error" role="alert">{{error}}</p></div><template v-else><OrderSyncControls :mutate="statusFeed.mutate" :states="states" :status-errors="statusErrors" :accounts="accounts" :visible="showSyncControls" :products="route==='products'" :show-full="route==='orders'"/>
<div v-if="error" class="error" role="alert">{{error}}</div>
<OrdersView v-if="route==='orders'" :key="linkedOrderShops??selectedShop" :accounts="scopeAccounts" :shop-label="shopLabel" :api="api" :status="orderStatus" :purchase-tab="purchaseTab" :counts="orderCounts" @filter="filterOrders" :orders="orders" :total="total" :sales-order-count="salesOrderCount" :paid-date="paidDate" :sales-status="salesStatus" :page="page" :loading="loading" v-model:query="query" @search="search" @turn="turn" @submitted="refresh" @tracking-updated="ordersChanged"/>
<div v-else-if="route==='shipped-summary'" class="workspace-account-list">
 <section v-for="account in accounts" :key="account.id">
  <h2 v-if="accounts.length>1">{{account.name}}</h2>
  <ShippedSummaryView :account="account.id" :api="api" :order-data-revision="orderDataRevisions[account.id]"/>
 </section>
</div>
<DailySalesView v-else-if="route==='daily-sales'" :section="dailySalesSection" :is-admin="user.isAdmin" :api="api" :sales-revisions="salesRevisions"/>
<SettlementsView v-else-if="route==='settlements'" :key="selectedShop+'|'+settlementFilters" :initial-filters="settlementFilters" :scope="shopScope" :shop-label="shopLabel" :linked-order="settlementOrder" :api="api" :can="can"/>
<SettlementsView v-else-if="route==='settlement-import'" key="settlement-summary" summary :stats-revision="settlementStatsRevision" :scope="shopScope" :shop-label="shopLabel" :api="api" :can="can">
 <template v-if="can('settlement-import')" #upload="{ refresh }"><SettlementImport :shop-label="shopLabel" :api="api" :revisions="settlementRevisions" @imported="refresh"/></template>
</SettlementsView>
<SettlementAnalysisView v-else-if="route==='settlement-analysis'" :scope="shopScope" :shop-label="shopLabel" :api="api" :ledger-revision="settlementLedgerRevision"/>
<CollectBoxView v-else-if="route==='collect-box'" :accounts="accounts" :api="api" :can-sync="can('accounts')"/>
<SettlementTaxView v-else-if="route==='settlement-tax'||route==='settlement-freight'" :key="route" :freight="route==='settlement-freight'" :scope="shopScope" :api="api" :ledger-revision="settlementLedgerRevision"/>
<ProductPricingView v-else-if="route==='product-pricing'"/>
<ShopOperationsView v-else-if="route==='shop-operations'" :api="api" :shop-label="shopLabel"/>
<NonShopCostsView v-else-if="route==='non-shop-costs'" :api="api"/>
<CostNamesView v-else-if="route==='cost-names'" :api="api" :is-admin="user.isAdmin"/>
<GMVNotificationsView v-else-if="route==='gmv-notifications'" :api="api"/>
<div v-else-if="route==='shipment-stats'" class="workspace-account-list">
 <section v-for="account in accounts" :key="account.id">
  <h2 v-if="accounts.length>1">{{account.name}}</h2>
  <ShipmentStatsView :account="account.id" :api="api"/>
 </section>
</div>
<div v-else-if="route==='tasks'" class="workspace-account-list">
 <section v-for="account in taskAccounts" :key="account.id">
  <h2 v-if="accounts.length>1">{{account.name}}</h2>
  <TasksView :account="account.id" :api="api"/>
 </section>
</div>
<ShopsView v-else-if="route==='shops'" :api="api" :accounts="accounts"/>
<RolesView v-else-if="route==='roles'" :api="api" :can="can" :menu-items="menuItems" :account-sections="accountSections"/>
<UsersView v-else-if="route==='users'" :api="api" :accounts="accounts" :is-admin="user.isAdmin"/><AccountsView :section="accountSection" :api="api" v-else-if="route==='accounts'" :can="can" :assigned-accounts="accounts" :accounts="accountSection==='browsers'?managedAccounts:accounts" :states="states" :busy="busy" :labels="labels" v-model:name="name" @add="add" @remove="removeAccount" @renamed="accountRenamed" @action="action"/>
<ProductsView v-else-if="route==='products'" :key="selectedShop" :scope="shopScope" :shop-label="shopLabel" :api="api"/>
<div v-else-if="route==='procurement'" class="procurement-accounts"><ProcurementView v-for="account in scopeAccounts" :key="shopKey(account.id,shopScope.shop)" :user="user" :account="account.id" :account-name="account.name" :multiple-accounts="scopeAccounts.length>1" :shop="shopScope.shop" :api="api"/></div>
<SuppliersView v-else-if="route==='suppliers'" :accounts="accounts" :api="api"/>
<div v-else class="workspace-account-list">
 <template v-for="account in accounts" :key="account.id">
  <p v-if="archives[account.id]?.error" class="error" role="alert">{{account.name}} · {{archives[account.id].error}}</p>
  <ArchivesView v-else :account-name="account.name" :archives="archives[account.id]?.items"/>
 </template>
</div>
</template></main></div></div>`};
createApp({components:{SessionGate,Workspace},template:`<SessionGate v-slot="{user,api,logout,busy}"><Workspace :key="JSON.stringify([user.id,user.isAdmin,user.roleId,user.permissions])" :user="user" :api="api" :session-busy="busy" @logout="logout"/></SessionGate>`}).mount('#app');
