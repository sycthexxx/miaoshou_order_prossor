import {ref,computed,watch,onUnmounted} from 'vue/dist/vue.esm-bundler.js';
import Pagination from '../components/Pagination.js';
import OrderCard from '../components/OrderCard.js';
import TrackingDialog from '../components/TrackingDialog.js';
import PackingDialog from '../components/PackingDialog.js';
export default {components:{OrderCard,Pagination,PackingDialog,TrackingDialog},props:['purchaseTab','status','counts','accounts','shopLabel','api','orders','total','page','loading','query','paidDate','salesStatus','salesOrderCount'],emits:['filter','search','turn','update:query','submitted','tracking-updated'],setup(props,{emit}){
 const tracking=ref(null);
 const dateInput=ref(props.paidDate),salesInput=ref(props.salesStatus);
 watch(()=>props.paidDate,value=>{dateInput.value=value});
 watch(()=>props.salesStatus,value=>{salesInput.value=value});
 function submitSearch(){emit('search',{paidDate:dateInput.value,salesStatus:salesInput.value})}
 function clearSalesFilters(){dateInput.value='';salesInput.value='';submitSearch()}
 const packingOrder=ref(null);
 const tabs=[{id:'waitProcess',label:'待处理'},{id:'waitShip',label:'待打单发货'},{id:'submitPlatform',label:'交运平台'},{id:'waitReceiverConfirm',label:'已发货'},{id:'isolation',label:'已搁置'},{id:'closed',label:'平台售后'},{id:'all',label:'全部'}];
 const suppliers=ref({}),saving=ref(false),sellerLoading=ref(false),sellerError=ref(''),saved=ref('');let serial=0;
 const sourceKey=s=>JSON.stringify([s.source||'',s.sourceSite||s.site||'',String(s.sourceItemId||s.productId||'')]);
 const sellerMap=computed(()=>Object.fromEntries(Object.entries(suppliers.value).map(([account,sellers])=>[
  account,Object.fromEntries(sellers.flatMap(seller=>seller.products.map(product=>[sourceKey(product),seller.id])))
 ])));
 async function loadSuppliers(){
  const ticket=++serial;suppliers.value={};sellerError.value='';saved.value='';sellerLoading.value=true;
  try{
   const result=await Promise.all(props.accounts.map(async a=>[a.id,await props.api(`/accounts/${a.id}/suppliers`)]));
   if(ticket===serial)suppliers.value=Object.fromEntries(result);
  }catch(e){if(ticket===serial)sellerError.value=e.message}
  finally{if(ticket===serial)sellerLoading.value=false}
 }
 async function assign(account,source,value,onSaved){
  if(saving.value)return;
  const ticket=serial;saving.value=true;sellerError.value='';saved.value='';
  try{
   const result=await props.api(`/accounts/${account}/source-supplier`,{method:'PUT',headers:{'Content-Type':'application/json'},body:JSON.stringify({source:source.source,site:source.sourceSite||'',productId:String(source.sourceItemId),supplierId:Number(value)})});
   if(ticket===serial){
    const key=sourceKey(source);
    for(const s of suppliers.value[account]||[]){
     s.products=s.products.filter(p=>sourceKey(p)!==key);
     if(s.id===Number(value))s.products.push({source:source.source,site:source.sourceSite||'',productId:String(source.sourceItemId)});
    }
    saved.value=value?'卖家已保存，同一货源的订单将沿用此关联。':'已取消该货源的卖家关联。';
    if(result.cacheRefreshError)sellerError.value=result.cacheRefreshError;
    onSaved?.();
   }
  }catch(e){if(ticket===serial)sellerError.value=e.message}finally{saving.value=false}
 }
 watch(()=>props.accounts.map(a=>a.id).join(','),loadSuppliers,{immediate:true});onUnmounted(()=>serial++);
 return{tracking,dateInput,salesInput,submitSearch,clearSalesFilters,packingOrder,tabs,suppliers,sellerMap,sourceKey,saving,sellerLoading,sellerError,saved,assign,loadSuppliers};
},template:`<section class="orders-view"><div class="order-status-tabs" role="group" aria-label="订单状态筛选"><button v-for="tab in tabs" :key="tab.id" :class="{active:status===tab.id}" :aria-pressed="status===tab.id" @click="$emit('filter',tab.id)">{{tab.label}}<span>({{counts?.[tab.id]||0}})</span></button></div><div v-if="status==='waitProcess'" class="order-purchase-tabs" role="group" aria-label="待处理出货状态"><button :class="{active:purchaseTab==='waitPurchase'}" :aria-pressed="purchaseTab==='waitPurchase'" @click="$emit('filter','waitProcess','waitPurchase')">未出货 <span>({{counts?.waitPurchase||0}})</span></button><button :class="{active:purchaseTab==='hasPurchase'}" :aria-pressed="purchaseTab==='hasPurchase'" @click="$emit('filter','waitProcess','hasPurchase')">已出货 <span>({{counts?.hasPurchase||0}})</span></button></div><div class="toolbar"><form class="order-search" @submit.prevent="submitSearch">
 <input :value="query" @input="$emit('update:query',$event.target.value)" placeholder="搜索订单号、商品标题、规格、店铺" aria-label="搜索本地订单">
 <label>付款日期 <input type="date" v-model="dateInput" aria-label="付款日期（北京时间）"></label>
 <label>销售类别 <select v-model="salesInput"><option value="">不限</option><option value="valid">有效订单</option><option value="cancelled">已取消</option><option value="total">全部已付款订单</option></select></label>
 <button :disabled="loading">查询</button>
 <button v-if="paidDate||salesStatus" type="button" class="secondary" :disabled="loading" @click="clearSalesFilters">清除筛选</button>
 </form><span class="result-count">当前筛选 <template v-if="salesOrderCount!=null"><b>{{salesOrderCount}}</b> 单 · </template><b>{{total}}</b> 个包裹</span><details class="order-help"><summary>使用说明</summary><div>数量为所选店铺本地已入库包裹数，不随关键词变化。未出货/已出货按妙手采购出货状态区分，不代表平台订单已发货。平台售后包含售后标记和退款订单。<br>在商品货源下指定卖家，同一货源的订单沿用关联。缺失字段显示“—”。</div></details></div><div v-if="sellerError" class="error" role="alert">{{sellerError}} <button class="secondary" @click="loadSuppliers" :disabled="sellerLoading">重试读取卖家</button></div><p v-if="saved" class="save-notice" role="status">{{saved}}</p><div class="order-scroll"><div class="order-grid-labels"><span>产品信息</span><span>订单金额</span><span>买家付款明细</span><span>收件人</span><span>包裹 / 物流信息</span><span>时间</span></div><OrderCard v-for="o in orders" :key="o.id" :order="o" :shop-label="shopLabel(o.accountId,o.shopId,o.shopName||o.platformShopName||'')" :suppliers="suppliers[o.accountId]||[]" :seller-map="sellerMap[o.accountId]||{}" :source-key="sourceKey" :saving="saving||sellerLoading||!!sellerError" @assign="(source,value,onSaved)=>assign(o.accountId,source,value,onSaved)" @pack="packingOrder=$event" @track="tracking={...$event,accountId:o.accountId}"/></div><div v-if="!orders.length" class="empty"><h3>{{loading?'正在读取订单…':'暂无符合条件的订单'}}</h3><p>切换店铺或调整搜索条件，也可以在账户管理中打开妙手浏览器采集订单。</p></div><Pagination :page="page" :total="total" :loading="loading" unit="个包裹" @change="$emit('turn',$event-page)"/><TrackingDialog v-if="tracking" :entry="tracking" :account="tracking.accountId" :api="api" @close="tracking=null" @updated="$emit('tracking-updated',tracking.accountId)"/><PackingDialog v-if="packingOrder" :order="packingOrder" :account="packingOrder.accountId" :api="api" @close="packingOrder=null" @submitted="$emit('submitted')"/></section>`};
