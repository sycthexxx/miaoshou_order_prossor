import {ref,watch} from 'vue/dist/vue.esm-bundler.js';
import {settlementMoney} from '../lib/settlement.js';
import './settlements.css';

export default {
 props:['api','scope','ledgerRevision','freight'],
 setup(props) {
  const bands=ref([]), loading=ref(false), error=ref('');
  watch([()=>props.scope.account,()=>props.scope.shop,()=>props.ledgerRevision],async ([account,shop],_,onCleanup)=>{
   let current=true;
   onCleanup(()=>{current=false});
   loading.value=true;
   error.value='';
   try {
    const rows=await props.api('/workspace/settlements/'+(props.freight?'freight':'tax')+'?'+new URLSearchParams({account,shop}));
    if(current) bands.value=rows;
   } catch(e) {
    if(current) error.value=e.message;
   } finally {
    if(current) loading.value=false;
   }
  },{immediate:true});
  const perGram=new Intl.NumberFormat('zh-CN',{minimumFractionDigits:3,maximumFractionDigits:3});
  const perHundred=new Intl.NumberFormat('zh-CN',{minimumFractionDigits:2,maximumFractionDigits:2});
  return {bands,loading,error,perGram,perHundred,money:settlementMoney};
 },
 template:`<section class="settlements">
  <section class="panel settlement-list">
   <h2>{{freight ? "结算运费" : "结算税费"}}</h2>
   <p class="settlement-muted">统计已回款、结算净额为正、账单无退款或退货运费且相应统计字段齐全的 MXN 订单。</p>
   <p v-if="loading" role="status">正在读取已回款订单…</p>
   <p v-else-if="error" role="alert" class="error">{{error}}</p>
   <template v-else>
    <div class="data-scroll"><table class="settlement-table">
     <thead v-if="freight"><tr><th scope="col">重量区间（g）</th><th scope="col">订单数</th><th scope="col">总运费（MXN/g）</th><th scope="col">折算每 100 g（MXN）</th><th scope="col">常见范围（MXN/g）</th></tr></thead>
     <thead v-else><tr><th scope="col">买家实付（MXN）</th><th scope="col">订单数</th><th scope="col">平均每单税费（MXN）</th><th scope="col">有效税费率</th><th scope="col">进口 IVA 占实付</th><th scope="col">运费样本</th><th scope="col">总克重</th><th scope="col">总运费</th><th scope="col">买家承担</th><th scope="col">平台承担</th><th scope="col">商家承担</th></tr></thead>
     <tbody>
      <tr v-for="row in bands" :key="row.max">
       <th scope="row">{{!row.min ? row.max+' 及以下' : row.max ? '大于 '+row.min+' 至 '+row.max : '大于 '+row.min}}</th>
       <td>{{row.orders}}</td>
       <template v-if="freight">
        <td>{{row.orders ? perGram.format(row.freight.average) : '—'}}</td>
        <td>{{row.orders ? perHundred.format(row.freight.average*100) : '—'}}</td>
        <td>{{row.orders >= 10 ? perGram.format(row.freight.low)+'～'+perGram.format(row.freight.high) : '—'}}</td>
       </template>
       <template v-else>
        <td>{{row.orders ? perHundred.format(row.averageAmount) : '—'}}</td>
        <td>{{row.orders ? perHundred.format(row.tax.average*100)+'%' : '—'}}</td>
        <td>{{row.orders ? perHundred.format(row.iva.average*100)+'%' : '—'}}</td>
        <td>{{row.shippingOrders}}</td>
        <td>{{row.shippingOrders ? perHundred.format(row.totalWeight)+' g' : '—'}}</td>
        <td v-for="key in ['total','buyer','platform','merchant']" :key="key">{{row.shippingOrders ? money(row.shipping[key],'MXN') : '—'}}</td>
       </template>
      </tr>
     </tbody>
    </table></div>
    <p v-if="freight" class="settlement-muted">总运费含国际段，按平台减免前金额统计。每克均值按总运费 ÷ 总重量计算。满 10 单时显示逐单每克费用的常见范围。</p>
    <p v-else class="settlement-muted">税费含进口 IVA、IVA、ISR、进口关税和反倾销税。有效税费率按税费总额 ÷ 买家实付总额计算。重量和运费只汇总字段齐全的订单，数量见「运费样本」。</p>
   </template>
  </section>
 </section>`
};
