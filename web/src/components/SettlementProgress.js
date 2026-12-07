import {computed,ref,watch} from 'vue/dist/vue.esm-bundler.js';

import {readSettlementSnapshot,settlementMoney} from '../lib/settlement.js';

const count=new Intl.NumberFormat('zh-CN');
const percent=new Intl.NumberFormat('zh-CN',{style:'percent',maximumFractionDigits:1});
const days=new Intl.NumberFormat('zh-CN',{maximumFractionDigits:1});

export default {
 props:['api','scope','shopLabel','refresh','statsRevision'],
 setup(props){
  const data=ref([]),shopMonth=ref(''),employeeMonth=ref(''),loading=ref(true),error=ref('');
  const months=computed(()=>{
   const totals=new Map();
   for(const row of data.value){
    if(!totals.has(row.month))totals.set(row.month,{month:row.month,orders:0,settled:0,payoutCny:0});
    const total=totals.get(row.month);
    total.orders+=row.orders;
    total.settled+=row.settled;
    total.payoutCny+=row.payoutCny||0;
   }
   return [...totals.values()].sort((a,b)=>b.month.localeCompare(a.month));
  });
  const shops=computed(()=>data.value.filter(row=>row.month===shopMonth.value)
   .sort((a,b)=>b.orders-a.orders||shopName(a).localeCompare(shopName(b),'zh-CN')));
  const employees=computed(()=>{
   const groups=new Map();
   for(const shop of data.value.filter(row=>row.month===employeeMonth.value)){
    const names=shop.employees||[];
    const key=names.length>1?JSON.stringify([shop.accountId,shop.shopId]):JSON.stringify(names);
    if(!groups.has(key))groups.set(key,{key,name:names.join('，')||'未分配员工',shops:[],shopRefs:[],orders:0,settled:0,payoutCny:0});
    const group=groups.get(key);
    group.shops.push(shopName(shop));
    group.shopRefs.push({accountId:shop.accountId,shopId:shop.shopId});
    group.orders+=shop.orders;
    group.settled+=shop.settled;
    group.payoutCny+=shop.payoutCny||0;
   }
   return [...groups.values()].sort((a,b)=>b.orders-a.orders||a.name.localeCompare(b.name,'zh-CN'));
  });
  const cycles=computed(()=>{
   const shops=new Map();
   const total={orders:0,days:0,invalid:0};
   for(const row of data.value){
    const key=row.accountId+'/'+row.shopId;
    if(!shops.has(key))shops.set(key,{key,accountId:row.accountId,shopId:row.shopId,orders:0,days:0});
    const shop=shops.get(key);
    shop.orders+=row.cycleOrders||0;
    shop.days+=row.cycleDays||0;
    total.orders+=row.cycleOrders||0;
    total.days+=row.cycleDays||0;
    total.invalid+=row.cycleInvalid||0;
   }
   return {total,shops:[...shops.values()].sort((a,b)=>b.orders-a.orders||shopName(a).localeCompare(shopName(b),'zh-CN'))};
  });
  function shopName(row){return props.shopLabel(row.accountId,row.shopId,'')||'店铺 '+row.shopId}
  function orderLink(row){
   return '#/settlements?'+new URLSearchParams({account:row.accountId||props.scope.account,shop:row.shopId||props.scope.shop,orderMonth:row.month});
  }
  function employeeLink(row){
   return '#/settlements?'+new URLSearchParams({orderMonth:employeeMonth.value,shops:JSON.stringify(row.shopRefs)});
  }
  function progress(row){return percent.format(row.settled/row.orders)}
  function stats(row){return count.format(row.settled)+' / '+count.format(row.orders)+' 单'}
  function average(row){return row.orders?days.format(row.days/row.orders)+' 天':'—'}
  watch([()=>props.scope.account,()=>props.scope.shop,()=>props.refresh,()=>props.statsRevision],async ([account,shop],_,onCleanup)=>{
   const controller=new AbortController();
   const {signal}=controller;
   onCleanup(()=>controller.abort());
   loading.value=true;error.value='';
   const params=new URLSearchParams({snapshot:'1'});
   if(account)params.set('account',account);
   if(shop)params.set('shop',shop);
   try{
    const rows=await readSettlementSnapshot(props.api,'/workspace/settlements/progress?'+params,signal);
    if(signal.aborted)return;
    data.value=rows;
    for(const selectedMonth of [shopMonth,employeeMonth]){
     if(!months.value.some(row=>row.month===selectedMonth.value))selectedMonth.value=months.value[0]?.month||'';
    }
   }catch(e){if(!signal.aborted)error.value=e.message}
   finally{if(!signal.aborted)loading.value=false}
  },{immediate:true});
  return {months,shops,employees,shopMonth,employeeMonth,loading,error,shopName,orderLink,employeeLink,progress,stats,cycles,average,count,money:settlementMoney};
 },
 template:`<section class="panel settlement-progress" aria-labelledby="settlement-progress-title">
  <h2 id="settlement-progress-title">月度结算进度</h2>
  <p class="settlement-muted">按买家付款月份（北京时间）统计。进度 = 已导入结算的订单数 ÷ 本机已付款订单总数，订单去重。回款按已付款批次的账单汇率折算。</p>
  <p v-if="error" class="error" role="alert">{{error}}</p>
  <p v-else-if="loading" role="status">后台正在计算月度结算进度…</p>
  <p v-else-if="!months.length" class="settlement-muted">当前范围暂无已付款订单</p>
  <div v-else class="settlement-progress-columns">
   <section>
    <h3>{{scope.shop?(shopLabel(scope.account,scope.shop,'')||'店铺 '+scope.shop):'全部授权店铺'}} · 按月</h3>
    <ul class="settlement-progress-list">
     <li v-for="row in months" :key="row.month">
      <a v-if="scope.shop" class="settlement-progress-link" :href="orderLink(row)" target="_blank" rel="noopener"><span>{{row.month}} ↗</span><span class="settlement-progress-with-amount">{{stats(row)}} <strong>{{progress(row)}}</strong> <span class="settlement-progress-amount">{{money(row.payoutCny,'CNY')}}</span></span></a>
      <div v-else><span>{{row.month}}</span><span class="settlement-progress-with-amount">{{stats(row)}} <strong>{{progress(row)}}</strong> <span class="settlement-progress-amount">{{money(row.payoutCny,'CNY')}}</span></span></div>
      <progress :aria-label="row.month+' 结算进度'" :value="row.settled" :max="row.orders"></progress>
     </li>
    </ul>
   </section>
   <section v-if="!scope.shop">
    <div class="settlement-progress-heading"><h3>分店铺</h3><select v-model="shopMonth" aria-label="分店铺月份"><option v-for="row in months" :key="row.month">{{row.month}}</option></select></div>
    <ul class="settlement-progress-list">
     <li v-for="row in shops" :key="row.accountId+'/'+row.shopId">
      <a class="settlement-progress-link" :href="orderLink(row)" target="_blank" rel="noopener"><span>{{shopName(row)}} ↗</span><span class="settlement-progress-with-amount">{{stats(row)}} <strong>{{progress(row)}}</strong> <span class="settlement-progress-amount">{{money(row.payoutCny??0,'CNY')}}</span></span></a>
      <span class="settlement-shop-employees">{{row.employees?.length ? row.employees.join('，') : '未分配员工'}}</span>
      <progress :aria-label="shopName(row)+'结算进度'" :value="row.settled" :max="row.orders"></progress>
     </li>
    </ul>
   </section>
   <section v-if="!scope.shop" aria-labelledby="settlement-employee-progress-title">
    <div class="settlement-progress-heading"><h3 id="settlement-employee-progress-title">分员工</h3><select v-model="employeeMonth" aria-label="分员工月份"><option v-for="row in months" :key="row.month">{{row.month}}</option></select></div>
    <ul class="settlement-progress-list">
     <li v-for="row in employees" :key="row.key">
      <a class="settlement-progress-link" :href="employeeLink(row)" target="_blank" rel="noopener"><span>{{row.name}} ↗</span><span class="settlement-progress-with-amount">{{stats(row)}} <strong>{{progress(row)}}</strong> <span class="settlement-progress-amount">{{money(row.payoutCny,'CNY')}}</span></span>
       <span class="settlement-shop-employees">{{row.shops.join('、')}}</span>
      </a>
      <progress :aria-label="row.name+'结算进度'" :value="row.settled" :max="row.orders"></progress>
     </li>
    </ul>
   </section>
  </div>
 </section>
 <section class="panel settlement-cycle" aria-labelledby="settlement-cycle-title">
  <h2 id="settlement-cycle-title">回款周期统计</h2>
  <p class="settlement-muted">按买家付款日到首次结算日的自然日差统计。付款日用北京时间，结算日取账单日期，同一订单计一次。</p>
  <p v-if="error" class="error" role="alert">{{error}}</p>
  <p v-else-if="loading" role="status">后台正在计算回款周期…</p>
  <template v-else>
   <div class="settlement-cycle-total">
    <span>{{scope.shop?(shopLabel(scope.account,scope.shop,'')||'店铺 '+scope.shop):'全部授权店铺'}} · 平均回款周期</span>
    <strong>{{average(cycles.total)}}</strong>
    <small>{{count.format(cycles.total.orders)}} 单参与统计</small>
   </div>
   <p v-if="cycles.total.invalid" class="settlement-muted">{{count.format(cycles.total.invalid)}} 单结算日期异常，已排除。</p>
   <div v-if="!scope.shop&&cycles.shops.length" class="data-scroll">
    <table class="settlement-cycle-table">
     <thead><tr><th scope="col">店铺</th><th scope="col">平均回款周期</th><th scope="col">样本单数</th></tr></thead>
     <tbody><tr v-for="shop in cycles.shops" :key="shop.key">
      <th scope="row">{{shopName(shop)}}</th><td>{{average(shop)}}</td><td>{{count.format(shop.orders)}}</td>
     </tr></tbody>
    </table>
   </div>
  </template>
 </section>`
};
