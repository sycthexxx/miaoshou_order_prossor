import {computed,ref,watch} from 'vue/dist/vue.esm-bundler.js';
import ProductImage from '../components/ProductImage.js';
import SettlementOrderDialog from '../components/SettlementOrderDialog.js';
import Pagination from '../components/Pagination.js';
import {settlementMoney} from '../lib/settlement.js';
import './settlements.css';

const feeLabels=['商家运费','进口 IVA','TikTok Shop 佣金费','SFP 服务费','每件成交商品的费用','联盟佣金','联盟店铺广告佣金'];
const weightFormat=new Intl.NumberFormat('zh-CN',{maximumFractionDigits:6});
const weight=value=>value==null?'—':weightFormat.format(value);
const signed=(cents,currency)=>(cents>0?'+':'')+settlementMoney(cents,currency);

export default {
 components:{Pagination,ProductImage,SettlementOrderDialog},
 props:['api','scope','shopLabel','ledgerRevision'],
 setup(props){
  const draft=ref(''),product=ref(''),group=ref(''),page=ref(1),listPage=ref(1),revision=ref(0);
  const feeDetail=ref(null),report=ref(null),loading=ref(true),error=ref('');
  function search(){
   product.value=draft.value.trim();
   group.value='';page.value=1;revision.value++;
  }
  function select(key){
   listPage.value=page.value;group.value=key;page.value=1;
  }
  function back(){group.value='';page.value=listPage.value}
  watch([()=>props.scope.account,()=>props.scope.shop],()=>{group.value='';page.value=1},{flush:'sync'});
  const params=computed(()=>{
   const q=new URLSearchParams({page:page.value});
   for(const [key,value] of Object.entries({...props.scope,productId:product.value,group:group.value})){
    if(value)q.set(key,value);
   }
   return q.toString();
  });
  watch([params,revision,()=>props.ledgerRevision],async ([query],_,onCleanup)=>{
   const controller=new AbortController();
   const {signal}=controller;
   onCleanup(()=>controller.abort());
   loading.value=true;error.value='';report.value=null;
   try{
    const result=await props.api('/workspace/settlements/analysis?'+query,{signal});
    if(signal.aborted)return;
    const last=Math.max(1,Math.ceil(result.count/result.pageSize));
    if(page.value>last){page.value=last;return}
    report.value=result;
   }catch(e){if(!signal.aborted)error.value=e.message}
   finally{if(!signal.aborted)loading.value=false}
  },{immediate:true});
  function orderLink(row,shop){
   return '#/settlements?'+new URLSearchParams({account:shop.accountId,shop:shop.shopId,order:row.order});
  }
  function showFees(row){
   const {accountId,shopId,currency}=report.value.selected;
   feeDetail.value={account:accountId,shop:shopId,order:row.order,feeScope:{order:row.order,currency,includeAliases:true}};
  }
  const comparison=computed(()=>{
   const low=report.value?.low, high=report.value?.high;
   if(!low||!high||low.order===high.order)return [];
   const row=(label,get)=>({label,low:get(low),high:get(high)});
   const field=(order,label)=>order.breakdown?.[label]??0;
   const fees=feeLabels.map(label=>row(label,order=>field(order,label)));
   const other=row('其他费用',order=>order.fees-feeLabels.reduce((sum,label)=>sum+field(order,label),0));
   return [
    row('买家实付',order=>order.buyerPaid),
    row('商家折扣',order=>field(order,'商家折扣')),
    {...row('商品计费重量',order=>order.productWeight),weight:true},
    {...row('赠品计费重量',order=>order.giftWeight),weight:true},
    {...row('总计费重量',order=>order.totalWeight),weight:true},
    row('客户退款',order=>field(order,'客户退款')),
    row('总成交额',order=>order.gross),
    row('总费用',order=>order.fees),
    ...[...fees,other].filter(item=>item.low||item.high).map(item=>({...item,fee:true})),
    row('调整金额',order=>order.adjustment),
    row('净回款',order=>order.net)
   ];
  });
  function compareDifference(item,currency){
   if(item.high==null||item.low==null)return '—';
   const difference=item.high-item.low;
   return item.weight?(difference>0?'+':'')+weight(difference):signed(difference,currency);
  }
  return {draft,product,group,page,report,loading,error,search,select,back,orderLink,feeDetail,showFees,comparison,compareDifference,weight,money:settlementMoney,
   retry:()=>revision.value++};
 },
 template:`<section class="settlements">
  <section class="panel settlement-list">
   <header class="settlement-toolbar"><h2>回款分析</h2></header>
   <p class="settlement-muted">按同店铺、同商品组合和数量比较。颜色和尺码可以不同，赠品单列。仅统计累计净回款大于 0 的订单。</p>
   <form class="settlement-form" @submit.prevent="search">
    <label class="settlement-search">商品 ID<input v-model="draft" type="search" inputmode="numeric" pattern="[0-9]+" maxlength="64" placeholder="输入 TikTok 商品 ID"></label>
    <button type="submit" :disabled="loading">查询</button>
   </form>
   <button v-if="group" type="button" class="text-button" @click="back">← 返回对比组</button>
   <p v-if="error" class="error" role="alert">{{error}} <button type="button" class="text-button" @click="retry">重试</button></p>
   <p v-else-if="loading" role="status">正在读取回款分析…</p>
   <p v-else-if="!report?.count" class="empty">{{group?'此对比组暂无记录':product?'该商品在当前范围内暂无净回款大于 0 的订单':'当前范围内暂无可比较的同商品订单'}}</p>
   <template v-else-if="!group">
    <p class="settlement-muted">共 <strong>{{report.count}}</strong> 组，其中 <strong>{{report.varied}}</strong> 组净回款不同。</p>
    <div class="data-scroll"><table class="settlement-table settlement-analysis-table">
     <thead><tr><th>店铺</th><th>商品与数量</th><th>订单数</th><th>最低净回款</th><th>最高净回款</th><th>差额</th><th>明细</th></tr></thead>
     <tbody><tr v-for="row in report.groups" :key="row.key">
      <td>{{shopLabel(row.accountId,row.shopId,'')||row.shopId}}</td>
      <td class="settlement-analysis-product">
       <div v-for="item in row.products" :key="item.id||item.name" class="settlement-analysis-product-row">
        <ProductImage :key="item.picUrlThumb||item.picUrl||item.originalPicUrl" :item="{...item,title:item.name}"/>
        <div>
         <div class="settlement-analysis-product-label">
          <strong :title="item.name||item.id">{{item.name||item.id}}</strong><span>× {{item.quantity}}</span>
         </div>
         <small v-if="item.id">{{item.id}}</small>
        </div>
       </div>
      </td>
      <td>{{row.count}}</td><td>{{money(row.min,row.currency)}}</td><td>{{money(row.max,row.currency)}}</td>
      <td class="settlement-cash">{{money(row.max-row.min,row.currency)}}</td>
      <td><button type="button" class="text-button" @click="select(row.key)">{{row.count>1?'查看对比':'查看明细'}}</button></td>
     </tr></tbody>
    </table></div>
   </template>
   <template v-else-if="report.selected">
    <h3>{{shopLabel(report.selected.accountId,report.selected.shopId,'')||report.selected.shopId}}</h3>
    <ul class="settlement-analysis-products">
     <li v-for="item in report.selected.products" :key="item.id||item.name" class="settlement-analysis-product-row">
      <ProductImage :key="item.picUrlThumb||item.picUrl||item.originalPicUrl" :item="{...item,title:item.name}"/>
      <div>{{item.name||item.id}} × {{item.quantity}} <small v-if="item.id">{{item.id}}</small></div>
     </li>
    </ul>
    <details v-if="comparison.length" class="settlement-analysis-comparison">
     <summary>最低与最高回款对比</summary>
     <p class="settlement-muted">净回款 = 总成交额 + 总费用（带正负号）+ 调整金额。差额为最高订单减去最低订单。</p>
     <div class="data-scroll"><table class="settlement-table settlement-analysis-table">
      <thead><tr><th>账单项目</th><th><a :href="orderLink(report.low,report.selected)" target="_blank" rel="noopener">最低 · {{report.low.order}} ↗</a></th><th><a :href="orderLink(report.high,report.selected)" target="_blank" rel="noopener">最高 · {{report.high.order}} ↗</a></th><th>差额</th></tr></thead>
      <tbody><tr v-for="item in comparison" :key="item.label">
       <th scope="row" :class="{'settlement-analysis-fee':item.fee}">{{item.label}}</th><td>{{item.weight?weight(item.low):money(item.low,report.selected.currency)}}</td><td>{{item.weight?weight(item.high):money(item.high,report.selected.currency)}}</td><td>{{compareDifference(item,report.selected.currency)}}</td>
      </tr></tbody>
     </table></div>
    </details>
    <h3>组内订单</h3>
    <p class="settlement-muted">总计费重量取整包账单重量。总运费含国际段，按平台减免前的金额计算。</p>
    <div class="data-scroll"><table class="settlement-table settlement-analysis-table">
     <thead><tr><th>订单号</th><th>最近结算</th><th>赠品</th><th>总计费重量</th><th>买家实付</th><th>买家实付运费</th><th>总运费</th><th>总成交额</th><th>总费用</th><th>调整金额</th><th>净回款</th></tr></thead>
     <tbody><tr v-for="row in report.orders" :key="row.order">
      <td><a :href="orderLink(row,report.selected)" target="_blank" rel="noopener">{{row.order}} ↗</a></td><td>{{row.date}}</td><td>{{row.gifts||'—'}}</td>
      <td>{{weight(row.totalWeight)}}</td>
      <td>{{money(row.buyerPaid,report.selected.currency)}}</td>
      <td>{{row.breakdown?.['买家支付运费']==null?'—':money(row.breakdown['买家支付运费'],report.selected.currency)}}</td>
      <td>{{money(row.totalFreight,report.selected.currency)}}</td>
      <td>{{money(row.gross,report.selected.currency)}}</td><td><button type="button" class="text-button" title="查看各项费用" @click="showFees(row)">{{money(row.fees,report.selected.currency)}}</button></td>
      <td>{{money(row.adjustment,report.selected.currency)}}</td><td class="settlement-cash" :class="{'settlement-deduction':row.net<0}">{{money(row.net,report.selected.currency)}}</td>
     </tr></tbody>
    </table></div>
   </template>
   <Pagination v-if="report?.count>report.pageSize" :page="page" :page-size="report.pageSize" :total="report.count"
    :unit="group?'单':'组'" :loading="loading" @change="page=$event"/>
  </section>
  <SettlementOrderDialog v-if="feeDetail" :entry="feeDetail" :shop-label="shopLabel" :api="api" @close="feeDetail=null"/>
 </section>`
};
