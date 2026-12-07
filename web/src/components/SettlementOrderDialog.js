import {computed,onMounted,ref,watch} from 'vue/dist/vue.esm-bundler.js';
import OrderBuyerPayment from './OrderBuyerPayment.js';
import {orderFeeGroups} from '../lib/settlement-fees.js';
import {settlementMoney} from '../lib/settlement.js';
export default {
 components:{OrderBuyerPayment},
 props:['api','entry','shopLabel'],emits:['close','open-document'],
 setup(props,{emit}){
  const dialog=ref(null),result=ref(null),error=ref(''),loading=ref(true),revision=ref(0);
  const orderAmounts=ref(null),amountLoading=ref(false),amountError=ref('');
  watch(()=>props.entry,()=>{
   orderAmounts.value=null;amountLoading.value=false;amountError.value='';
  });
  async function loadAmounts(){
   if(orderAmounts.value||amountLoading.value)return;
   const entry=props.entry;
   amountLoading.value=true;amountError.value='';
   try{
    const data=await props.api('/workspace/settlements/order?'+new URLSearchParams({account:entry.account,shop:entry.shop,order:entry.order,amounts:'1'}));
    if(entry===props.entry)orderAmounts.value=data;
   }catch(e){if(entry===props.entry)amountError.value=e.message}
   finally{if(entry===props.entry)amountLoading.value=false}
  }
  function toggleAmounts(event){if(event.currentTarget.open&&!amountError.value)loadAmounts()}
  function orderPrice(order){
   const price=order.orderPackageAmountDetail?.orderAmount??order.orderInfo?.orderAmount;
   return price==null||price===''||!Number.isFinite(Number(price))?'—':settlementMoney(Math.round(Number(price)*100),order.currency||'');
  }
  watch([()=>props.entry,revision],async (_,__,onCleanup)=>{
   let current=true;onCleanup(()=>{current=false});
   result.value=null;loading.value=true;error.value='';
   try{
    const {account,shop,order}=props.entry;
    const data=await props.api('/workspace/settlements/order?'+new URLSearchParams({account,shop,order}));
    if(current)result.value=data;
   }catch(e){if(current)error.value=e.message}
   finally{if(current)loading.value=false}
  },{immediate:true});
  const groups=computed(()=>{
   const byStatement=new Map();
   for(const line of result.value?.lines||[]){
    const key=line.currency+'/'+line.statementId;
    if(!byStatement.has(key))byStatement.set(key,{key,statementId:line.statementId,date:line.date,currency:line.currency,
     paymentId:line.paymentId,status:line.status,paymentCompleted:line.paymentCompleted,net:0,lines:[]});
    const group=byStatement.get(key);
    group.lines.push(line);
    group.net+=line.net;
   }
   return Array.from(byStatement.values());
  });
  const feeGroups=computed(()=>props.entry.feeScope?orderFeeGroups(result.value?.lines||[],props.entry.feeScope):[]);
  function openDocument(view,id){
   emit('open-document',{view,id,account:props.entry.account,shop:props.entry.shop});
  }
  const presentFields=fields=>Object.entries(fields||{}).filter(([,v])=>v&&!(Number(v)===0));
  onMounted(()=>dialog.value?.showModal());
  return {dialog,result,error,loading,revision,orderAmounts,amountLoading,amountError,loadAmounts,toggleAmounts,orderPrice,groups,feeGroups,openDocument,presentFields,money:settlementMoney};
 },
 template:`<dialog class="settlement-dialog" ref="dialog" @cancel.prevent="$emit('close')" aria-labelledby="settlement-detail-title">
  <header class="settlement-dialog-header"><div><h2 id="settlement-detail-title">{{entry.feeScope ? "订单费用明细" : "订单结算明细"}}</h2><span>{{shopLabel(entry.account,entry.shop,'')}} · {{entry.order}}</span></div><button type="button" class="secondary" @click="$emit('close')">关闭</button></header>
  <div class="settlement-dialog-body">
   <p v-if="loading" role="status">正在读取流水…</p>
   <p v-else-if="error" class="error" role="alert">{{error}} <button class="text-button" type="button" @click="revision++">重试</button></p>
   <template v-else-if="entry.feeScope">
    <p v-if="!feeGroups.length" class="empty">暂无符合条件的结算费用</p>
    <section v-for="group in feeGroups" :key="group.currency">
     <div class="settlement-detail-total"><span>总费用 <b>{{money(group.total,group.currency)}}</b></span></div>
     <div v-if="group.items.length" class="data-scroll">
      <table class="settlement-table">
       <thead><tr><th scope="col">账单费用项目</th><th scope="col">金额</th></tr></thead>
       <tbody><tr v-for="[name,amount] in group.items" :key="name"><th scope="row">{{name}}</th><td>{{money(amount,group.currency)}}</td></tr></tbody>
      </table>
     </div>
     <p v-else class="settlement-muted">各项费用合计为零。</p>
    </section>
   </template>
   <template v-else>
    <dl v-if="entry.localOrder" class="settlement-statement-documents">
     <div><dt>订单付款日期</dt><dd>{{entry.localOrder.orderPaidDate}}</dd></div>
     <div v-if="entry.localOrder.gmv"><dt>订单 GMV</dt><dd v-for="(amount,currency) in entry.localOrder.gmv.byCurrency" :key="currency">{{money(amount,currency)}}</dd></div>
    </dl>
    <div class="settlement-detail-total"><span v-if="result?.totals?.length">本单累计净结算 <b v-for="t in result?.totals" :key="t.currency" :class="{'settlement-deduction':t.net<0}">{{money(t.net,t.currency)}}</b></span></div>
    <details class="settlement-statement" :key="entry.account+'/'+entry.shop+'/'+entry.order" @toggle="toggleAmounts">
     <summary class="settlement-statement-header">订单金额与买家实付款</summary>
     <div class="settlement-line">
      <p v-if="amountLoading" role="status">正在读取订单金额…</p>
      <p v-else-if="amountError" role="alert" class="error">{{amountError}} <button type="button" class="text-button" @click="loadAmounts">重试</button></p>
      <template v-else-if="orderAmounts?.length">
       <section v-for="(order,index) in orderAmounts" :key="index">
        <p v-if="orderAmounts.length>1">包裹 {{index+1}}</p>
        <dl class="settlement-line-amounts"><div><dt>订单金额</dt><dd>{{orderPrice(order)}}</dd></div></dl>
        <OrderBuyerPayment :order="order" expanded/>
       </section>
      </template>
      <p v-else-if="orderAmounts">暂无本机订单金额记录</p>
     </div>
    </details>
    <p v-if="!result?.lines?.length" class="empty">暂无结算记录</p>
    <section v-for="group in groups" :key="group.key" class="settlement-statement">
     <header class="settlement-statement-header">
      <h3>结算日期 <time :datetime="group.date">{{group.date}}</time></h3>
      <div class="settlement-period-net"><span>本单本次净结算</span><strong :class="{'settlement-deduction':group.net<0}">{{money(group.net,group.currency)}}</strong></div>
      <dl class="settlement-statement-documents">
       <div><dt>结算单 ID</dt><dd><button type="button" class="text-button" title="查看整张结算单" @click="openDocument('statements',group.statementId)">{{group.statementId}}</button></dd></div>
       <div><dt>付款 ID</dt><dd>
        <button v-if="group.paymentId&&group.status" type="button" class="text-button" title="查看整批付款" @click="openDocument('payments',group.paymentId)">{{group.paymentId}}</button>
        <template v-else>{{group.paymentId||'暂无关联付款'}}</template>
       </dd></div>
       <div v-if="group.paymentId"><dt>付款状态</dt><dd>{{group.status||'待导入付款记录'}}</dd></div>
       <div v-if="group.paymentCompleted"><dt>付款完成日期</dt><dd><time :datetime="group.paymentCompleted">{{group.paymentCompleted}}</time></dd></div>
      </dl>
     </header>
     <article v-for="line in group.lines" :key="line.row" class="settlement-line">
      <header><span>{{line.kind}}<b v-if="line.isGift" class="settlement-gift">赠品</b></span><strong :class="{'settlement-deduction':line.net<0}">{{money(line.net,line.currency)}}</strong></header>
      <p v-if="line.variant||line.sku||line.quantity"><small>{{[line.variant,line.sku?'SKU '+line.sku:'',line.quantity?'×'+line.quantity:''].filter(Boolean).join(' · ')}}</small></p>
      <dl class="settlement-line-amounts"><div><dt>成交额</dt><dd>{{money(line.gross)}}</dd></div><div><dt>费用</dt><dd>{{money(line.fees)}}</dd></div><div v-if="line.adjustment"><dt>调整</dt><dd>{{money(line.adjustment)}}</dd></div><div v-if="line.kind==='订单'"><dt>买家实付</dt><dd>{{money(line.buyerPaid)}}</dd></div></dl>
      <details><summary>{{line.filename}} · 订单详情第 {{line.row}} 行</summary><dl class="settlement-raw"><div v-for="[k,v] in presentFields(line.fields)" :key="k"><dt>{{k}}</dt><dd>{{v}}</dd></div></dl></details>
     </article>
    </section>
   </template>
  </div>
 </dialog>`
};
