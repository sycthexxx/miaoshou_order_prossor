import {computed,ref,watch} from 'vue/dist/vue.esm-bundler.js';
import SettlementProgress from '../components/SettlementProgress.js';
import SettlementOrderDialog from '../components/SettlementOrderDialog.js';
import Pagination from '../components/Pagination.js';
import {readSettlementSnapshot,settlementMoney} from '../lib/settlement.js';
import './settlements.css';

const tabs=[['orders','订单回款'],['statements','结算单'],['payments','付款批次']];
const shippingColumns=[['total','总运费'],['buyer','买家承担'],['platform','平台承担'],['merchant','商家承担']];
const weightFormat=new Intl.NumberFormat('zh-CN',{maximumFractionDigits:3});
const payoutLabels={paid:'已回款',unsettled:'未回款'};
const ratioFormat=new Intl.NumberFormat('zh-CN',{style:'percent',maximumFractionDigits:2});
export default {
 components:{SettlementProgress,SettlementOrderDialog,Pagination},
 props:{api:Function,scope:Object,shopLabel:Function,linkedOrder:String,can:Function,summary:Boolean,initialFilters:String,statsRevision:Number},
 setup(props){
  const initial=new URLSearchParams(props.initialFilters);
  const view=ref('orders'),draft=ref(props.linkedOrder||''),query=ref(draft.value),match=ref(''),dateBy=ref(initial.get('dateBy')==='paid'?'paid':'settled'),from=ref(initial.get('from')||''),to=ref(initial.get('to')||'');
  const page=ref(1),refresh=ref(0),loading=ref(true),error=ref(''),report=ref(null),detail=ref(null);
  const orderMonth=initial.get('orderMonth')||'',payout=ref('');
  const shopList=initial.get('shops')||'';
  const groupShops=computed(()=>{
   try{
    const shops=JSON.parse(shopList);
    return Array.isArray(shops)?shops.filter(s=>s?.accountId&&s?.shopId).map(s=>props.shopLabel(s.accountId,s.shopId,'')||s.shopId):[];
   }catch{return []}
  });
  const documentScope=ref(null),previousViews=[];
  const canRead=computed(()=>props.can('settlements'));
  const negativeOnly=computed(()=>initial.get('negative')==='1'&&view.value==='orders'&&!documentScope.value);
  const monthlyOrders=computed(()=>orderMonth&&view.value==='orders'&&!documentScope.value);
  function detailLink(currency){
   const params=new URLSearchParams({dateBy:dateBy.value});
   for(const [key,value] of Object.entries({...props.scope,from:from.value,to:to.value})){
    if(value)params.set(key,value);
   }
   if(currency){params.set('negative','1');params.set('currency',currency)}
   return '#/settlements?'+params;
  }
  const params=computed(()=>{
   const q=new URLSearchParams({view:props.summary?'statements':view.value,page:page.value,dateBy:dateBy.value});
   if(props.summary)q.set('snapshot','1');
   for(const [key,value] of Object.entries({...props.scope,q:query.value,from:monthlyOrders.value?'':from.value,to:monthlyOrders.value?'':to.value,match:view.value==='orders'&&!monthlyOrders.value?match.value:''})){
    if(value)q.set(key,value);
   }
   if(monthlyOrders.value){
    q.set('orderMonth',orderMonth);
    if(shopList)q.set('shops',shopList);
    if(payout.value)q.set('payout',payout.value);
   }
   if(documentScope.value){
    const {account,shop,kind,id}=documentScope.value;
    q.set('account',account);q.set('shop',shop);q.set(kind,id);
   }
   if(negativeOnly.value){
    q.set('negative','1');
    if(initial.get('currency'))q.set('currency',initial.get('currency'));
   }
   return q.toString();
  });
  function reload(){refresh.value++}
  function settlementRatio(comparison){
   return comparison.gmv>0?ratioFormat.format(comparison.net/comparison.gmv):'—';
  }
  function search(){page.value=1;query.value=draft.value.trim();refresh.value++}
  function selectView(id,searchId=''){
   previousViews.length=0;documentScope.value=null;detail.value=null;
   view.value=id;match.value='';draft.value=searchId;query.value=searchId;page.value=1;
  }
  function openDocument({view:nextView,id,account,shop},kind=nextView==='payments'?'paymentId':'statementId'){
   previousViews.push({view:view.value,scope:documentScope.value,detail:detail.value,draft:draft.value,query:query.value,
    from:from.value,to:to.value,dateBy:dateBy.value,match:match.value,page:page.value});
   documentScope.value={account,shop,kind,id};detail.value=null;view.value=nextView;
   draft.value='';query.value='';from.value='';to.value='';dateBy.value='settled';match.value='';page.value=1;
  }
  function openRow(row,nextView,kind,id=row[kind]){
   openDocument({view:nextView,id,account:row.accountId,shop:row.shopId},kind);
  }
  function back(){
   const last=previousViews.pop();
   if(!last)return;
   view.value=last.view;documentScope.value=last.scope;draft.value=last.draft;query.value=last.query;
   from.value=last.from;to.value=last.to;dateBy.value=last.dateBy;match.value=last.match;page.value=last.page;detail.value=last.detail;
  }
  function showOrder(row){detail.value={account:row.accountId,shop:row.shopId,order:row.order||row.transactionId,...(monthlyOrders.value?{localOrder:row}: {})}}
  function showFees(row,currency=row.currency){
   const doc=documentScope.value;
   const monthly=Boolean(monthlyOrders.value);
   const order=row.order||row.transactionId;
   detail.value={account:row.accountId,shop:row.shopId,order,feeScope:{
    order,includeAliases:monthly,adjustment:!row.order,currency,
    dateBy:monthly?'':dateBy.value,from:monthly?'':from.value,to:monthly?'':to.value,query:monthly?'':query.value,
    statementId:doc?.kind==='statementId'?doc.id:'',paymentId:doc?.kind==='paymentId'?doc.id:''
   }};
  }
  watch([()=>props.linkedOrder,()=>props.scope.account,()=>props.scope.shop],([order,account,shop])=>{
   if(order&&account&&shop&&canRead.value){selectView('orders',order);detail.value={account,shop,order}}
  },{immediate:true});
  watch([from,to,dateBy,match,payout],()=>{page.value=1},{flush:'sync'});
  watch([canRead,params,refresh,()=>props.statsRevision],async ([allowed,url],previous,onCleanup)=>{
   const controller=new AbortController();
   const {signal}=controller;
   onCleanup(()=>controller.abort());
   if(!allowed||!props.summary||url!==previous?.[1])report.value=null;
   error.value='';loading.value=false;
   if(!allowed)return;
   if(!monthlyOrders.value&&from.value&&to.value&&from.value>to.value){error.value='结束日期应晚于或等于开始日期';return}
   loading.value=true;
   try{
    const path='/workspace/settlements?'+url;
    const result=props.summary?await readSettlementSnapshot(props.api,path,signal):await props.api(path,{signal});
    if(!signal.aborted)report.value=result;
   }catch(e){if(!signal.aborted){report.value=null;error.value=e.message}}
   finally{if(!signal.aborted)loading.value=false}
  },{immediate:true});
  return {tabs,shippingColumns,weightFormat,view,draft,match,dateBy,from,to,page,loading,error,report,detail,canRead,negativeOnly,detailLink,orderMonth,monthlyOrders,payout,payoutLabels,groupShops,refresh,reload,settlementRatio,search,selectView,showOrder,showFees,openDocument,openRow,documentScope,back,money:settlementMoney};
 },
 template:`<section class="settlements">
  <slot name="upload" :refresh="reload"/>
  <template v-if="canRead">
   <section class="panel settlement-report">
    <div v-if="documentScope" class="settlement-document-nav"><button type="button" class="text-button" @click="back">← 返回上一级</button><span>{{shopLabel(documentScope.account,documentScope.shop,'')}} · {{documentScope.kind==='statementId'?'结算单':'付款批次'}} <b>{{documentScope.id}}</b></span></div>
    <header class="settlement-toolbar"><h2>{{summary?'回款汇总':'回款明细'}}</h2><button type="button" class="secondary" @click="refresh++" :disabled="loading">刷新</button></header>
    <div v-if="!monthlyOrders" class="settlement-filters"><label>日期口径<select v-model="dateBy"><option value="settled">结算日期</option><option value="paid">付款完成日期</option></select></label>
     <label>开始日期<input type="date" v-model="from" :max="to||undefined"></label><label>结束日期<input type="date" v-model="to" :min="from||undefined"></label>
    </div>
    <template v-if="summary">
    <p v-if="error" class="error" role="alert">{{error}}</p>
    <p v-else-if="loading" role="status">后台正在计算回款汇总…</p>
    <div v-for="t in report?.totals" :key="t.currency" class="settlement-metrics">
     <div><span>当前明细净结算</span><b>{{money(t.net,t.currency)}}</b></div><div><span>订单净结算</span><strong>{{money(t.orderNet,t.currency)}}</strong></div>
     <div><span>赔付及调整</span><strong>{{money(t.adjustment,t.currency)}}</strong></div>
     <div>
      <span>负数结算额</span>
      <a v-if="t.negativeOrderNet<0" :href="detailLink(t.currency)" class="settlement-negative" :aria-label="'查看负数结算订单 '+money(t.negativeOrderNet,t.currency)">{{money(t.negativeOrderNet,t.currency)}}</a>
      <strong v-else>{{money(0,t.currency)}}</strong>
      <span>已计入订单净结算</span>
     </div>
     <div>
      <span>其中平台已付款</span><strong>{{money(t.paid,t.currency)}}</strong>
      <span class="settlement-paid-label">平台打款（整批）</span><strong>{{money(t.paidAmountCny??0,'CNY')}}</strong>
     </div>
    </div>
    <section v-if="report?.gmvComparison&&(report.gmvComparison.orders||report.gmvComparison.skipped)" class="settlement-gmv-comparison" aria-label="GMV 与结算">
     <dl>
      <div><dt>对应订单 GMV</dt><dd>{{report.gmvComparison.orders?money(report.gmvComparison.gmv,'MXN'):'—'}}</dd></div>
      <div><dt>对应订单净结算</dt><dd>{{report.gmvComparison.orders?money(report.gmvComparison.net,'MXN'):'—'}}</dd></div>
      <div><dt>结算 / GMV</dt><dd>{{settlementRatio(report.gmvComparison)}}</dd></div>
     </dl>
     <p class="settlement-muted">{{report.gmvComparison.orders}} 单参与统计<span v-if="report.gmvComparison.skipped">，{{report.gmvComparison.skipped}} 单缺少可用的 MXN GMV</span></p>
    </section>
    <p v-if="!loading&&!error&&!report?.totals?.length" class="settlement-muted">当前范围暂无回款数据</p>
    </template>
   </section>
   <SettlementProgress v-if="summary" :scope="scope" :api="api" :shop-label="shopLabel" :refresh="refresh" :stats-revision="statsRevision"/>
   <section v-else class="panel settlement-list">
    <div class="settlement-tabs" role="group" aria-label="账单维度"><button v-for="[id,label] in tabs" :key="id" type="button" :aria-pressed="id===view" @click="selectView(id)">{{label}}</button></div>
    <div v-if="negativeOnly" class="settlement-document-nav"><strong>仅显示负数结算订单</strong><a :href="detailLink()">清除筛选</a></div>
    <div v-if="monthlyOrders" class="settlement-document-nav">
     <strong>{{orderMonth}} · 买家付款月份（北京时间）<template v-if="scope.shop"> · {{shopLabel(scope.account,scope.shop,'')||scope.shop}}</template><template v-else-if="groupShops.length"> · {{groupShops.join('、')}}</template></strong>
     <a :href="detailLink()">查看常规账单明细</a>
    </div>
    <p v-if="monthlyOrders" class="settlement-muted">匹配到结算记录即计为已回款，包含金额为 0 的订单。负数回款按本单各币种的累计净结算额筛选。</p>
    <form @submit.prevent="search" class="settlement-form">
     <label class="settlement-search">账单查询<input v-model="draft" placeholder="订单号、结算单号或付款 ID" type="search"></label>
     <label v-if="monthlyOrders">回款状态<select v-model="payout" aria-label="回款状态"><option value="">全部</option><option value="paid">已回款</option><option value="unpaid">未回款</option><option value="negative">负数回款</option></select></label>
     <label v-else-if="view==='orders'">匹配状态<select v-model="match"><option value="">全部</option><option value="matched">已匹配</option><option value="pending">待匹配</option></select></label>
     <button type="submit" :disabled="loading">查询</button>
    </form>
    <p v-if="error" role="alert" class="error">{{error}}</p>
    <p v-else-if="loading" role="status">正在读取回款…</p>
    <p v-else-if="!report?.items?.length" class="empty">没有符合条件的记录</p>
    <div v-else class="data-scroll"><table class="settlement-table" :class="{'settlement-order-table':view==='orders'}">
     <thead><tr><th>店铺</th><th>{{view==='orders'?'订单号':view==='statements'?'结算单号':'付款 ID'}}</th>
      <th v-if="view==='orders'">付款 ID</th>
      <th v-if="view==='orders'">订单付款日期</th>
      <th>{{view==='orders'?'最近结算':view==='statements'?'结算日期':'付款日期'}}</th>
      <template v-if="view==='orders'">
       <th>订单 GMV</th><th>总克重</th><th v-for="[key,label] in shippingColumns" :key="key">{{label}}</th><th>总费用</th>
      </template><th v-if="negativeOnly">负数结算额</th><th>{{view==='payments'?'整批原币结算额':view==='statements'?'整张结算单净额':'本单净结算'}}</th>
      <template v-if="view==='statements'"><th>费用</th><th>付款 ID</th></template><template v-if="view==='payments'"><th>整批付款金额<small class="settlement-currency-note">账单未注明币种</small></th><th>汇率</th></template>
      <th>{{monthlyOrders?'回款状态':view==='orders'?'本机订单':'付款状态'}}</th></tr></thead>
     <tbody><tr v-for="r in report.items" :key="r.accountId+'/'+r.shopId+'/'+r.currency+'/'+(r.order||r.transactionId||r.statementId||r.paymentId)">
      <td>{{shopLabel(r.accountId,r.shopId,'')||r.shopId}}</td><td><button v-if="view==='orders'" type="button" class="text-button" @click="showOrder(r)">{{r.order||r.transactionId}}<small v-if="!r.order">（调整单）</small></button>
       <button v-else-if="view==='statements'" type="button" class="text-button" title="查看此结算单的订单" @click="openRow(r,'orders','statementId')">{{r.statementId}}</button>
       <button v-else type="button" class="text-button" title="查看此付款批次的结算单" @click="openRow(r,'statements','paymentId')">{{r.paymentId}}</button></td>
      <td v-if="view==='orders'">
       <div v-for="payment in r.payments" :key="payment.id">
        <button v-if="payment.available" type="button" class="text-button" title="查看整批付款" @click="openRow(r,'payments','paymentId',payment.id)">{{payment.id}}</button>
        <template v-else>{{payment.id}}<small class="settlement-currency-note">待导入付款记录</small></template>
       </div>
       <span v-if="!r.payments?.length" title="暂无关联付款">—</span>
      </td>
      <td v-if="view==='orders'"><time v-if="r.orderPaidDate" :datetime="r.orderPaidDate">{{r.orderPaidDate}}</time><span v-else title="暂无订单付款日期">—</span></td>
      <td>{{r.date||'—'}}</td>
      <td v-if="view==='orders'" class="settlement-order-gmv">
       <template v-if="r.gmv">
        <strong v-for="(amount,currency) in r.gmv.byCurrency" :key="currency">{{money(amount,currency)}}</strong>
        <small v-if="r.gmv.cnyCents!=null&&(r.gmv.byCurrency.CNY==null||Object.keys(r.gmv.byCurrency).length>1)">折合 {{money(r.gmv.cnyCents,'CNY')}}</small>
       </template>
       <span v-else title="暂无订单 GMV">—</span>
      </td>
      <template v-if="view==='orders'">
       <td>{{r.totalWeight==null?'—':weightFormat.format(r.totalWeight)+' g'}}</td>
       <td v-for="[key] in shippingColumns" :key="key">
        <div v-for="(split,currency) in r.shipping" :key="currency">{{money(split[key],currency)}}</div>
        <span v-if="!r.shipping">—</span>
       </td>
       <td>
        <template v-if="monthlyOrders && r.feesByCurrency">
         <div v-for="(fee,currency) in r.feesByCurrency" :key="currency"><button type="button" class="text-button" title="查看各项费用" @click="showFees(r,currency)">{{money(fee,currency)}}</button></div>
        </template>
        <button v-else-if="!monthlyOrders && r.fees!=null" type="button" class="text-button" title="查看各项费用" @click="showFees(r)">{{money(r.fees,r.currency)}}</button>
        <span v-else>—</span>
       </td>
      </template>
      <td v-if="negativeOnly" class="settlement-cash">{{money(r.net-r.adjustment,r.currency)}}</td><td class="settlement-cash"><template v-if="monthlyOrders">
       <div v-for="(amount,currency) in r.netByCurrency" :key="currency" :class="{'settlement-deduction':amount<0}">{{money(amount,currency)}}</div><span v-if="!r.netByCurrency">—</span>
      </template><template v-else>{{money(r.net,r.currency)}}</template></td>
      <template v-if="view==='statements'"><td>{{money(r.fees,r.currency)}}</td><td><button v-if="r.paymentId&&r.status" type="button" class="text-button" title="查看整批付款" @click="openRow(r,'payments','paymentId')">{{r.paymentId}}</button><template v-else>{{r.paymentId||'—'}}</template></td></template>
      <template v-else-if="view==='payments'"><td>{{money(r.paidAmount)}}</td><td>{{r.exchangeRate||'—'}}</td></template>
      <td>{{monthlyOrders?payoutLabels[r.payoutStatus]:view==='orders'?(r.order?(r.matched?'已匹配':'待匹配'):'无关联订单'):r.status||(r.paymentId?'待导入付款记录':'暂无关联付款')}}</td></tr></tbody>
    </table></div>
    <Pagination v-if="report?.count" :page="page" :page-size="report.pageSize" :total="report.count" :loading="loading" @change="page=$event"/>
   </section>
   <SettlementOrderDialog v-if="detail" :entry="detail" :shop-label="shopLabel" :api="api" @open-document="openDocument" @close="detail=null"/>
  </template>
 </section>`
};
