import {computed,onMounted,onUnmounted,ref,watch,inject} from 'vue/dist/vue.esm-bundler.js';
import {settlementMoney} from '../lib/settlement.js';
import {openJSONStream} from '../lib/json-stream.js';
import './settlements.css';
import CostReceiptButton from '../components/CostReceiptButton.js';
import OperatingCostDialog from '../components/OperatingCostDialog.js';

const money=amount=>settlementMoney(amount,'CNY');
const route='#/shop-operations';
const beijingMonth=new Intl.DateTimeFormat('sv-SE',{timeZone:'Asia/Shanghai',year:'numeric',month:'2-digit'});
function recentMonths(){
 const to=beijingMonth.format(new Date());
 const [year,month]=to.split('-').map(Number);
 const from=new Date(Date.UTC(year,month-6,1)).toISOString().slice(0,7);
 return {from,to};
}
function validRange(from,to){
 const month=/^\d{4}-(0[1-9]|1[0-2])$/;
 if(!month.test(from)||!month.test(to)||from.startsWith('0000')||from>to)return false;
 const index=value=>Number(value.slice(0,4))*12+Number(value.slice(5));
 return index(to)-index(from)<6;
}

export default {
 components:{OperatingCostDialog,CostReceiptButton},
 props:['api','shopLabel'],
 setup(props){
  const can=inject('hasPermission',()=>false);
  const search=ref(''),result=ref(null),loading=ref(true),error=ref(''),connection=ref(''),reconnect=ref(0),empty=ref(false);
  const costDialog=ref(null),costNotice=ref(''),costError=ref(''),deleting=ref(false),entryOpen=ref(false);
  let pending=null;
  function applySnapshot(snapshot){
   result.value=snapshot.state==='empty'?null:snapshot.data;
   empty.value=snapshot.state==='empty';
  }
  function entryOpenChanged(open){
   entryOpen.value=open;
   if(!open&&pending){
    applySnapshot(pending);
    pending=null;
   }
  }
  function costChanged(message){
   costNotice.value=message;costError.value='';
  }
  async function deleteCost(cost){
   if(deleting.value||!window.confirm('确认删除「'+cost.name+'」'+money(cost.amountCents)+'？'))return;
   deleting.value=true;costError.value='';costNotice.value='';
   try{
    await props.api('/workspace/costs/'+cost.id+'?kind=shop',{method:'DELETE'});
    costChanged('成本已删除');
   }catch(e){costError.value=e.message}
   finally{deleting.value=false}
  }
  const params=computed(()=>new URLSearchParams(search.value));
  const month=computed(()=>params.value.get('month'));
  const range=computed(()=>{
   const from=params.value.get('from'),to=params.value.get('to');
   return validRange(from,to)?{from,to}:recentMonths();
  });
  const startMonth=ref(''),endMonth=ref(''),rangeError=ref('');
  const streamQuery=computed(()=>new URLSearchParams(month.value?{month:month.value,group:params.value.get('group')||''}:range.value).toString());
  const readHash=()=>{
   search.value=location.hash.split('?')[1]||'';
   startMonth.value=range.value.from;endMonth.value=range.value.to;rangeError.value='';
  };
  function applyRange(){
   if(!validRange(startMonth.value,endMonth.value)){
    rangeError.value='请选择起止月份，区间最多六个月。';
    return;
   }
   rangeError.value='';
   location.hash=route+'?'+new URLSearchParams({from:startMonth.value,to:endMonth.value});
  }
  function resetRange(){
   const {from,to}=recentMonths();
   startMonth.value=from;endMonth.value=to;rangeError.value='';
   location.hash=route;
  }
  readHash();
  onMounted(()=>window.addEventListener('hashchange',readHash));
  onUnmounted(()=>window.removeEventListener('hashchange',readHash));
  watch([streamQuery,reconnect],([query],[previousQuery],onCleanup)=>{
   if(query!==previousQuery){
    result.value=null;pending=null;empty.value=false;
   }
   error.value='';loading.value=!result.value;connection.value='';
   const disconnect=openJSONStream('/api/workspace/shop-operations/ws?'+query,{
    onConnecting:()=>{connection.value='正在连接实时更新…'},
    onDisconnect:()=>{connection.value='实时连接已断开，正在重连…'},
    onMessage:snapshot=>{
     connection.value='';
     if(snapshot?.state==='calculating'){
      loading.value=!result.value;
      return true;
     }
     loading.value=false;
     if(snapshot?.state==='ready'||snapshot?.state==='empty'){
      error.value='';
      if(entryOpen.value)pending=snapshot;
      else applySnapshot(snapshot);
      return true;
     }
     error.value='读取店铺运营成本失败，请重新连接。';
     return false;
    }
   });
   onCleanup(disconnect);
  },{immediate:true});
  const backLink=computed(()=>route+'?'+new URLSearchParams(range.value));
  const detailLink=(month,group)=>route+'?'+new URLSearchParams({month,group,...range.value});
  const ordersLink=(day,shops)=>'#/orders?'+new URLSearchParams({paidDate:day,salesStatus:'valid',shops:JSON.stringify(shops)});
  const payoutsLink=(month,shops)=>'#/settlements?'+new URLSearchParams({orderMonth:month,shops:JSON.stringify(shops)});
  return {startMonth,endMonth,rangeError,applyRange,resetRange,backLink,costDialog,costNotice,costError,costChanged,entryOpenChanged,entryOpen,deleteCost,deleting,payoutsLink,money,month,result,loading,error,connection,reconnect,empty,detailLink,ordersLink,can};
 },
 template:`<section class="settlements">
  <section class="panel settlement-report">
   <header class="settlement-toolbar"><h2>店铺运营成本</h2><button v-if="error||connection" type="button" class="secondary" :disabled="entryOpen" @click="reconnect++">重新连接</button></header>
   <p class="settlement-muted">订单按买家付款月份（北京时间）统计，成本按录入的成本月份归集，仅计入关联员工或店铺且有日期的成本。订单回款按所属订单的买家付款月份归集，使用已打款批次的账单汇率折合 CNY，计入退款等负数。利润 = 订单回款 − 已录入运营成本。</p>
   <p v-if="month"><a :href="backLink">← 返回月度汇总</a></p>
   <form v-else class="settlement-filters" @submit.prevent="applyRange">
    <label>开始月份<input v-model="startMonth" type="month" required :disabled="entryOpen"></label>
    <label>结束月份<input v-model="endMonth" type="month" required :disabled="entryOpen"></label>
    <button type="submit" :disabled="entryOpen">查询</button>
    <button type="button" class="secondary" :disabled="entryOpen" @click="resetRange">最近六个月</button>
   </form>
   <p v-if="rangeError" class="error" role="alert">{{rangeError}}</p>
   <p v-if="connection" class="settlement-muted" role="status">{{connection}}</p>
   <p v-if="error" class="error" role="alert">{{error}}</p>
   <p v-else-if="loading&&!result" role="status">正在读取运营数据…</p>
   <p v-else-if="empty||(!month&&result&&!result.length)" class="empty">所选月份暂无店铺运营数据</p>
  </section>
  <OperatingCostDialog ref="costDialog" :api="api" :shop-label="shopLabel" @changed="costChanged" @open-change="entryOpenChanged"/>
  <p v-if="costNotice" role="status">{{costNotice}}</p>
  <p v-if="costError" class="error" role="alert">{{costError}}</p>
  <template v-if="result">
   <section v-if="month" class="panel settlement-report">
    <h3>{{month}} · {{result.label}}<template v-if="result.shops?.length">（{{result.shops.join('、')}}）</template></h3>
    <div class="settlement-metrics finance-metrics">
     <div><span>订单 GMV</span><strong>{{money(result.gmv)}}</strong><span>{{result.orders}} 单</span></div>
     <div><span>订单回款</span><strong>{{money(result.payout)}}</strong><a v-if="result.shopRefs?.length" :href="payoutsLink(month,result.shopRefs)">查看回款明细</a></div>
     <div><span>运营成本</span><strong>{{money(result.cost)}}</strong></div>
     <div><span>利润</span><strong :class="{'settlement-deduction':result.payout<result.cost}">{{money(result.payout-result.cost)}}</strong></div>
    </div>
    <p v-if="result.incomplete" class="settlement-muted">{{result.incomplete}} 个包裹缺少金额或汇率，GMV 按可折算金额计算。</p>
    <h4>订单 GMV 明细</h4>
    <p v-if="!result.days?.length" class="empty">当前月份暂无订单 GMV</p>
    <div v-else class="data-scroll"><table class="settlement-table">
     <thead><tr><th scope="col">买家付款日期</th><th scope="col">有效订单</th><th scope="col">订单 GMV</th></tr></thead>
     <tbody><tr v-for="day in result.days" :key="day.date">
      <th scope="row">{{day.date}}</th><td><a v-if="day.orders&&can('orders')" :href="ordersLink(day.date,result.shopRefs)">{{day.orders}} 单 ↗</a><template v-else>{{day.orders}} 单</template></td><td>{{money(day.gmv)}}</td>
     </tr></tbody>
    </table></div>
    <header class="cost-history-heading"><h4>运营成本明细</h4><button type="button" class="operation-add-cost" @click="costDialog.openEntry(month,result)">添加成本</button></header>
    <p v-if="!result.costs?.length" class="empty">当前月份暂无已录入运营成本</p>
    <div v-else class="data-scroll"><table class="settlement-table">
     <thead><tr><th scope="col">成本日期</th><th scope="col">成本名称</th><th scope="col">关联范围</th><th scope="col">金额</th><th scope="col">报销凭据</th><th scope="col">操作</th></tr></thead>
     <tbody><tr v-for="cost in result.costs" :key="cost.id"><td>{{cost.costDate}}</td><th scope="row">{{cost.name}}</th><td>{{cost.shop||(cost.employee+' · 全部店铺')}}</td><td>{{money(cost.amountCents)}}</td>
      <td><CostReceiptButton :cost="cost" @preview="costDialog.viewReceipt($event)"/></td>
      <td><div class="cost-row-actions"><button type="button" class="text-button" @click="costDialog.openEntry(month,result,cost)">修改</button><button type="button" class="text-button danger" :disabled="deleting" @click="deleteCost(cost)">删除</button></div></td></tr></tbody>
    </table></div>
   </section>
   <section v-else v-for="period in result" :key="period.month" class="panel settlement-report">
    <h3>{{period.month}}</h3>
    <p v-if="period.incomplete" class="settlement-muted">{{period.incomplete}} 个包裹缺少金额或汇率，GMV 按可折算金额计算。</p>
    <div class="data-scroll"><table class="settlement-table">
     <thead><tr><th scope="col">员工及店铺</th><th scope="col">有效订单</th><th scope="col">订单 GMV</th><th scope="col">订单回款</th><th scope="col">运营成本</th><th scope="col">利润</th></tr></thead>
     <tbody><tr v-for="row in period.groups" :key="row.key">
      <th scope="row"><div class="cost-page-actions"><a :href="detailLink(period.month,row.key)">{{row.label}}<template v-if="row.shops?.length">（{{row.shops.join('、')}}）</template> ↗</a><button type="button" class="operation-add-cost" @click="costDialog.openEntry(period.month,row)">添加成本</button></div></th>
      <td>{{row.orders}}</td><td>{{money(row.gmv)}}</td><td>{{money(row.payout)}}</td><td>{{money(row.cost)}}</td>
      <td :class="{'settlement-deduction':row.payout<row.cost}">{{money(row.payout-row.cost)}}</td>
     </tr></tbody>
     <tfoot><tr><th scope="row">月度合计</th><td>{{period.orders}}</td><td>{{money(period.gmv)}}</td><td>{{money(period.payout)}}</td><td>{{money(period.cost)}}</td><td :class="{'settlement-deduction':period.payout<period.cost}">{{money(period.payout-period.cost)}}</td></tr></tfoot>
    </table></div>
   </section>
  </template>
 </section>`
};
