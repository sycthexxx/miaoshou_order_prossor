import {computed,onMounted,onUnmounted,ref,watch,inject} from 'vue/dist/vue.esm-bundler.js';
import ProcurementDateField from '../components/ProcurementDateField.js';

const salesDay=new Intl.DateTimeFormat('sv-SE',{timeZone:'Asia/Shanghai',year:'numeric',month:'2-digit',day:'2-digit'});
const amount=new Intl.NumberFormat('zh-CN',{minimumFractionDigits:2,maximumFractionDigits:2});
const money=(cents,currency='CNY')=>currency+' '+amount.format(cents/100);
const seconds=new Intl.DateTimeFormat('zh-CN',{timeZone:'Asia/Shanghai',hour:'2-digit',minute:'2-digit',second:'2-digit',hourCycle:'h23'});
const currencyTotals=day=>Object.entries(day?.byCurrency||{}).filter(([currency])=>currency!=='CNY');
const missingTotal=day=>day?.incomplete>0&&day.incomplete===day.packages&&day.cnyCents===0;
const chartAxis=new Intl.NumberFormat('zh-CN',{maximumFractionDigits:2});
const chartLeft=82,chartRight=676,chartTop=20,chartBottom=205;
const orderMetrics=[
 {label:'有效订单数',status:'valid',key:'orders'},
 {label:'取消单数',status:'cancelled',key:'cancelledOrders'},
 {label:'总单数',status:'total',key:'totalOrders'}
];
const discountMetrics=[
 {label:'TikTok 商品折扣',key:'productDiscount'},
 {label:'TikTok 运费折扣',key:'shippingDiscount'}
];

export default {
 components:{ProcurementDateField},
 props:['api','salesRevisions','section','isAdmin'],
 setup(props){
  const can=inject('hasPermission',()=>true);
  const snapshot=ref(null),error=ref(''),loading=ref(false),today=ref(salesDay.format());
  const refreshing=ref(false);
  const range=ref(null),rangeResult=ref(null),rangeLoading=ref(false),rangeError=ref('');
  const editingRange=ref(false),startInput=ref(''),endInput=ref('');
  const rangeButton=ref(null),rangePanel=ref(null);
  let request=0,rangeRequest=0,timer,retryTimer;
  async function load(refresh=false,attempt=0){
   clearTimeout(retryTimer);
   const ticket=++request;
   loading.value=true;
   if(!attempt)error.value='';
   try{
    const result=await props.api('/workspace/daily-sales'+(refresh?'?refresh=1':''));
    if(ticket===request){snapshot.value=result;error.value=''}
   }catch(e){
    if(ticket===request){
     error.value=e.message;
     const delay=Math.min(15000,1000*2**Math.min(attempt,4));
     retryTimer=setTimeout(()=>load(refresh,attempt+1),delay);
    }
   }
   finally{if(ticket===request)loading.value=false}
  }
  async function refresh(){
   refreshing.value=true;
   try{
    const pending=props.section==='trend'&&range.value?loadRange(range.value):load(true);
    await Promise.all([pending,new Promise(resolve=>setTimeout(resolve,450))]);
   }finally{refreshing.value=false}
  }
  function toggleRange(){
   if(!editingRange.value){
    startInput.value=range.value?.start||today.value;
    endInput.value=range.value?.end||today.value;
   }
   editingRange.value=!editingRange.value;
  }
  function closeRange(){
   editingRange.value=false;
   rangeButton.value?.focus();
  }
  function dismissOutside(event){
   if(editingRange.value&&!rangeButton.value?.contains(event.target)&&!rangePanel.value?.contains(event.target)&&!event.target.closest('.procurement-calendar')){
    editingRange.value=false;
   }
  }
  async function loadRange(dates){
   const ticket=++rangeRequest;
   rangeLoading.value=true;
   rangeError.value='';
   try{
    const result=await props.api('/workspace/daily-sales?'+new URLSearchParams(dates));
    if(ticket===rangeRequest)rangeResult.value=result;
   }catch(e){if(ticket===rangeRequest)rangeError.value=e.message}
   finally{if(ticket===rangeRequest)rangeLoading.value=false}
  }
  function applyRange(){
   range.value={start:startInput.value,end:endInput.value};
   rangeResult.value=null;
   closeRange();
   void loadRange(range.value);
  }
  function resetRange(){
   ++rangeRequest;
   range.value=null;rangeResult.value=null;rangeLoading.value=false;rangeError.value='';editingRange.value=false;
  }
  const current=computed(()=>range.value?rangeResult.value?.total:snapshot.value?.days[today.value]);
  const hasCurrent=computed(()=>range.value?!!rangeResult.value:!!snapshot.value);
  const attribution=computed(()=>(range.value?rangeResult.value:snapshot.value)?.attribution||[]);
  const discountSummary=computed(()=>{
   const product=current.value?.productDiscount,shipping=current.value?.shippingDiscount;
   const byCurrency={...product?.byCurrency};
   for(const [currency,cents] of Object.entries(shipping?.byCurrency||{})){
    byCurrency[currency]=(byCurrency[currency]??0)+cents;
   }
   return {
    cnyCents:(product?.cnyCents??0)+(shipping?.cnyCents??0),
    cnyEntries:Math.min(product?.cnyEntries??0,shipping?.cnyEntries??0),
    byCurrency
   };
  });
  const discountTotal=discount=>!hasCurrent.value||(!discount?.cnyEntries&&current.value?.packages)?'—':money(discount?.cnyCents||0);
  const month=computed(()=>today.value.slice(0,7));
  const monthly=computed(()=>{
   const total={cnyCents:0,byCurrency:{},packages:0,incomplete:0,orders:0,cancelledOrders:0,totalOrders:0};
   for(const [date,day] of Object.entries(snapshot.value?.days||{})){
    if(!date.startsWith(month.value+'-')||date>today.value)continue;
    for(const field of ['cnyCents','packages','incomplete','orders','cancelledOrders','totalOrders']){
     total[field]+=day[field]??0;
    }
    for(const [currency,cents] of Object.entries(day.byCurrency||{})){
     total.byCurrency[currency]=(total.byCurrency[currency]??0)+cents;
    }
   }
   return total;
  });
  const history=computed(()=>Object.entries(snapshot.value?.days||{}).filter(([day])=>day<today.value).sort(([a],[b])=>b.localeCompare(a)));
  const updatedAt=computed(()=>(props.section==='trend'&&range.value?rangeResult.value:snapshot.value)?.refreshedAt);
  const updated=computed(()=>updatedAt.value?seconds.format(new Date(updatedAt.value)):'');
  const dailyTotal=day=>missingTotal(day)?'—':money(day?.cnyCents||0);
  const mxnTotal=day=>day?.byCurrency?.MXN==null&&day?.incomplete?'—':money(day?.byCurrency?.MXN||0,'MXN');
  const hovered=ref(null);
  const chart=computed(()=>{
   const end=Date.parse(today.value);
   const days=Array.from({length:30},(_,index)=>{
    const date=new Date(end-(29-index)*86400000).toISOString().slice(0,10);
    const totals=snapshot.value?.days[date];
    return {date,totals,cents:missingTotal(totals)?null:totals?.cnyCents||0,x:chartLeft+(chartRight-chartLeft)*index/29};
   });
   const values=days.map(day=>day.cents??0);
   const min=Math.min(0,...values),max=Math.max(0,...values);
   const rough=(max-min)/4||100;
   const magnitude=10**Math.floor(Math.log10(rough));
   const step=Math.max(1,magnitude*([1,2,5,10].find(size=>size*magnitude>=rough)||10));
   const low=Math.floor(min/step)*step,high=Math.ceil(max/step)*step||step;
   const y=value=>chartBottom-(value-low)/(high-low)*(chartBottom-chartTop);
   const points=days.map(point=>({...point,y:point.cents===null?null:y(point.cents)}));
   let drawn=false;
   const path=points.map(point=>{
    if(point.y===null){drawn=false;return ''}
    const command=drawn?'L':'M';drawn=true;
    return command+point.x+' '+point.y;
   }).join(' ');
   const ticks=Array.from({length:Math.round((high-low)/step)+1},(_,index)=>{
    const value=low+step*index;
    return {value,y:y(value),label:chartAxis.format(value/100)};
   });
   return {points,path,ticks,dates:[0,6,12,18,24,29].map(index=>points[index])};
  });
  const focusedDay=computed(()=>chart.value.points.find(point=>point.date===hovered.value)||chart.value.points.at(-1));
  const ordersLink=(status,shops)=>{
   const query=new URLSearchParams({paidDate:today.value,salesStatus:status});
   if(shops)query.set('shops',JSON.stringify(shops));
   return '#/orders?'+query;
  };
  watch([()=>props.salesRevisions,loading],()=>{
   if(loading.value||error.value||!snapshot.value)return;
   const {revisions,shopRevision}=snapshot.value;
   const changed=Object.entries(props.salesRevisions).some(([account,revision])=>
    revision.shops>shopRevision||(revisions?.[account]!==undefined&&BigInt(revision.orders||0)>BigInt(revisions[account]||0)));
   if(changed)void load();
  });
  void load();
  watch(today,()=>load());
  onMounted(()=>{
   timer=setInterval(()=>{today.value=salesDay.format()},30000);
   document.addEventListener('pointerdown',dismissOutside);
  });
  onUnmounted(()=>{
   ++request;++rangeRequest;clearInterval(timer);clearTimeout(retryTimer);
   document.removeEventListener('pointerdown',dismissOutside);
  });
  return {can,current,hasCurrent,attribution,history,today,month,monthly,updated,updatedAt,refresh,refreshing,loading,error,snapshot,money,currencyTotals,dailyTotal,mxnTotal,chart,hovered,focusedDay,orderMetrics,discountMetrics,discountSummary,discountTotal,ordersLink,range,rangeLoading,rangeError,editingRange,startInput,endInput,rangeButton,rangePanel,toggleRange,closeRange,applyRange,resetRange};
 },
 template:`<section class="daily-sales" aria-label="销售 GMV">
  <nav class="daily-sales-subnav" aria-label="销售 GMV 子页">
   <a href="#/daily-sales" :aria-current="section==='trend'?'page':undefined">30 天走势</a>
   <a href="#/daily-sales/history" :aria-current="section==='history'?'page':undefined">历史明细</a>
  </nav>
  <p v-if="error" class="error" role="alert">{{error}}，将自动重试。</p>
  <div :class="{'daily-sales-periods':section==='trend'}">
  <section :class="section==='trend'?'daily-sales-today':'daily-sales-history'" aria-labelledby="daily-sales-card-title">
   <header class="daily-sales-card-header" @keydown.esc="editingRange&&closeRange()">
    <div>
     <h2 id="daily-sales-card-title">{{section==='trend'?(range?'区间 GMV':isAdmin?'今日 GMV（全部店铺）':'今日 GMV（已授权店铺）'):'历史 GMV'}}</h2>
     <button v-if="section==='trend'" ref="rangeButton" type="button" class="text-button daily-sales-date" :aria-expanded="editingRange" :aria-controls="editingRange?'daily-sales-range-panel':undefined" aria-label="自定义付款日期区间" @click="toggleRange">
      {{range?range.start+' 至 '+range.end:today}} ▾
     </button>
     <form v-if="section==='trend'&&editingRange" id="daily-sales-range-panel" ref="rangePanel" class="daily-sales-range" aria-label="付款日期区间" @submit.prevent="applyRange">
      <b>付款日期</b>
      <div class="daily-sales-range-fields">
       <ProcurementDateField v-model="startInput" label="开始日期" :max="endInput"/>
       <span aria-hidden="true">–</span>
       <ProcurementDateField v-model="endInput" label="结束日期" :min="startInput"/>
      </div>
      <div class="daily-sales-range-actions">
       <button type="button" class="secondary" @click="closeRange">取消</button>
       <button :disabled="rangeLoading||!startInput||!endInput||startInput>endInput">统计</button>
      </div>
     </form>
    </div>
    <div class="daily-sales-refresh-controls">
     <span v-if="updated" class="daily-sales-updated">统计时间 <time :datetime="updatedAt" title="北京时间">{{updated}}</time></span>
     <button class="secondary daily-sales-refresh" type="button" :class="{'is-refreshing':refreshing}" :disabled="refreshing||(section==='trend'&&range?rangeLoading:loading)"
      :aria-label="refreshing?'正在刷新统计':'刷新统计'" :aria-busy="refreshing"
      :title="refreshing?'正在刷新统计':'刷新统计'" @click="refresh">
      <span aria-hidden="true">↻</span>
     </button>
    </div>
   </header>
   <template v-if="section==='trend'">
   <button v-if="range" type="button" class="text-button daily-sales-date" @click="resetRange">回到今天</button>
   <p v-if="rangeLoading" class="daily-sales-range-status" role="status"><span aria-hidden="true">↻</span> 正在统计…</p>
   <p v-if="rangeError" class="error" role="alert">{{rangeError}}</p>
   <strong>{{hasCurrent?dailyTotal(current):'—'}}</strong>
   <div class="daily-sales-currencies">
    <span v-for="[currency,total] in currencyTotals(current)" :key="currency">{{money(total,currency)}}</span>
   </div>
   <div class="daily-sales-today-metrics">
   <dl class="daily-sales-order-counts">
    <div v-for="metric in orderMetrics" :key="metric.status"><dt>{{metric.label}}</dt><dd>
     {{hasCurrent?(current?.[metric.key]??0):'—'}}
     <a v-if="!range&&can('orders')" :href="ordersLink(metric.status)" target="_blank" rel="noopener" :aria-label="'查看'+metric.label+'（新标签页）'">查看 ↗</a>
    </dd></div>
   </dl>
   <div class="daily-sales-discount-group">
   <dl class="daily-sales-discounts">
    <div v-for="metric in discountMetrics" :key="metric.key">
     <dt>{{metric.label}}</dt>
     <dd>{{discountTotal(current?.[metric.key])}}
      <span v-for="[currency,total] in currencyTotals(current?.[metric.key])" :key="currency">{{money(total,currency)}}</span>
     </dd>
    </div>
   </dl>
   <dl class="daily-sales-discounts daily-sales-discount-total">
    <div><dt>折扣合计</dt>
     <dd>{{discountTotal(discountSummary)}}
      <span v-for="[currency,total] in currencyTotals(discountSummary)" :key="currency">{{money(total,currency)}}</span>
     </dd>
    </div>
   </dl>
   </div>
   </div>
   <small v-if="current?.incomplete">{{current.incomplete}} 个包裹缺少金额或汇率，CNY 合计可能不完整</small>
   </template>
   <template v-else>
    <div v-if="history.length" class="table-wrap"><table>
     <thead><tr><th scope="col">付款日期</th><th scope="col">GMV（CNY）</th><th scope="col">原币金额</th><th scope="col">包裹数</th></tr></thead>
     <tbody><tr v-for="[day,totals] in history" :key="day">
      <th scope="row"><time :datetime="day">{{day}}</time></th>
      <td><b>{{dailyTotal(totals)}}</b><small v-if="totals.incomplete" class="daily-sales-incomplete">{{totals.incomplete}} 个数据不全</small></td>
      <td><div class="daily-sales-currencies"><span v-for="[currency,total] in currencyTotals(totals)" :key="currency">{{money(total,currency)}}</span></div></td>
      <td>{{totals.packages}}</td>
     </tr></tbody>
    </table></div>
    <p v-else>{{loading?'正在读取销售数据…':'暂无历史 GMV'}}</p>
   </template>
  </section>
  <section v-if="section==='trend'" class="daily-sales-month" aria-labelledby="month-sales-title">
   <header class="daily-sales-card-header">
    <div><h2 id="month-sales-title">本月 GMV</h2><time :datetime="month">{{month}}</time></div>
   </header>
   <strong>{{snapshot?dailyTotal(monthly):'—'}}</strong>
   <div class="daily-sales-currencies">
    <span v-for="[currency,total] in currencyTotals(monthly)" :key="currency">{{money(total,currency)}}</span>
   </div>
   <dl class="daily-sales-order-counts">
    <div v-for="metric in orderMetrics" :key="metric.status"><dt>{{metric.label}}</dt><dd>{{snapshot?monthly[metric.key]:'—'}}</dd></div>
   </dl>
   <small v-if="monthly.incomplete">{{monthly.incomplete}} 个包裹缺少金额或汇率，CNY 合计可能不完整</small>
  </section>
  </div>
  <section v-if="section==='trend'&&hasCurrent" class="daily-sales-history" aria-labelledby="employee-sales-title">
   <header class="daily-sales-card-header"><h2 id="employee-sales-title">{{range?'区间员工 GMV':'今日员工 GMV'}}</h2></header>
   <div v-if="attribution.length" class="table-wrap"><table>
    <thead><tr><th scope="col">员工</th><th scope="col">店铺</th><th scope="col">GMV（CNY）</th><th scope="col">原币金额</th><th scope="col">有效订单</th><th scope="col">取消单数</th><th scope="col">总单数</th></tr></thead>
    <tbody><tr v-for="row in attribution" :key="row.key">
     <th scope="row">{{row.label}}</th>
     <td>{{row.shops.join('、')}}</td>
     <td><b>{{dailyTotal(row.total)}}</b><small v-if="row.total.incomplete" class="daily-sales-incomplete">{{row.total.incomplete}} 个数据不全</small></td>
     <td><div class="daily-sales-currencies"><span v-for="[currency,total] in currencyTotals(row.total)" :key="currency">{{money(total,currency)}}</span></div></td>
     <td v-for="metric in orderMetrics" :key="metric.key">
      <a v-if="!range&&row.shopRefs?.length&&can('orders')" class="daily-sales-order-link" :href="ordersLink(metric.status,row.shopRefs)" target="_blank" rel="noopener" :aria-label="'查看'+row.label+'的'+metric.label+'（新标签页）'">{{row.total[metric.key]}}</a>
      <span v-else>{{row.total[metric.key]}}</span>
     </td>
    </tr></tbody>
   </table></div>
   <p v-else>暂无已分配店铺</p>
  </section>
  <section v-if="section==='trend'" class="daily-sales-chart" aria-labelledby="gmv-chart-title">
   <header><h2 id="gmv-chart-title">近 30 天 GMV</h2>
    <div v-if="snapshot" class="daily-sales-chart-value">
     <time :datetime="focusedDay.date">{{focusedDay.date}}</time>
     <strong>{{dailyTotal(focusedDay.totals)}}</strong>
     <small v-if="focusedDay.totals?.incomplete">数据未齐</small>
    </div>
   </header>
   <div v-if="snapshot" class="daily-sales-plot">
   <svg viewBox="0 0 700 240" role="img" aria-label="最近 30 天按日统计的人民币 GMV 折线图" @pointerleave="hovered=null">
    <g v-for="tick in chart.ticks" :key="tick.value">
     <line x1="82" x2="676" :y1="tick.y" :y2="tick.y"/>
     <text x="73" :y="tick.y" text-anchor="end" dominant-baseline="middle">{{tick.label}}</text>
    </g>
    <text v-for="point in chart.dates" :key="point.date" :x="point.x" y="227" text-anchor="middle">{{point.date.slice(5)}}</text>
    <path :d="chart.path" class="daily-sales-line" />
    <g v-for="point in chart.points" :key="point.date">
     <circle v-if="point.y!==null" :cx="point.x" :cy="point.y" :r="focusedDay.date===point.date?4.5:2.3"/>
     <rect :data-date="point.date" :x="point.x-10" y="12" width="20" height="201" fill="transparent" @pointerenter="hovered=point.date"/>
    </g>
   </svg>
   <div v-if="hovered" class="daily-sales-tooltip" role="tooltip" :class="{'above-point':(focusedDay.y ?? 120)>=120}"
    :style="{'--point-x':focusedDay.x/7+'%','--point-y':(focusedDay.y ?? 120)/2.4+'%'}">
    <time :datetime="focusedDay.date">{{focusedDay.date}}</time>
    <dl>
     <div><dt>GMV</dt><dd>{{dailyTotal(focusedDay.totals)}}</dd></div>
     <div><dt>原币 GMV</dt><dd>{{mxnTotal(focusedDay.totals)}}</dd></div>
     <div><dt>订单数</dt><dd>{{focusedDay.totals?(focusedDay.totals.orders??'—'):0}}</dd></div>
    </dl>
   </div>
   </div>
   <p v-else>{{loading?'正在读取销售数据…':'暂无走势数据'}}</p>
  </section>
 </section>`
};
