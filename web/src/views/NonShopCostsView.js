import {ref,watch} from 'vue/dist/vue.esm-bundler.js';
import Pagination from '../components/Pagination.js';
import OperatingCostDialog from '../components/OperatingCostDialog.js';
import CostReceiptButton from '../components/CostReceiptButton.js';
import {settlementMoney} from '../lib/settlement.js';

const money=cents=>settlementMoney(cents,'CNY');

export default {
 components:{Pagination,OperatingCostDialog,CostReceiptButton},
 props:['api'],
 setup(props){
  const report=ref(null),month=ref(''),nameId=ref(''),page=ref(1),revision=ref(0),filters=ref('');
  const costDialog=ref(null),loading=ref(true),loadError=ref(''),notice=ref(''),costError=ref(''),deleting=ref(false);
  function applyFilters(){
   const query=new URLSearchParams();
   if(month.value){
    const [year,number]=month.value.split('-').map(Number);
    const lastDay=new Date(Date.UTC(year,number,0)).getUTCDate();
    query.set('from',month.value+'-01');
    query.set('to',month.value+'-'+String(lastDay).padStart(2,'0'));
   }
   if(nameId.value)query.set('nameId',nameId.value);
   page.value=1;filters.value=query.toString();
  }
  function resetFilters(){
   month.value='';nameId.value='';applyFilters();
  }
  function costChanged(message){
   notice.value=message;costError.value='';revision.value++;
  }
  async function deleteCost(cost){
   if(deleting.value||!window.confirm('确认删除「'+cost.name+'」'+money(cost.amountCents)+'？'))return;
   deleting.value=true;costError.value='';notice.value='';
   try{
    await props.api('/workspace/costs/'+cost.id+'?kind=non-shop',{method:'DELETE'});
    costChanged('成本已删除');
   }catch(e){costError.value=e.message}
   finally{deleting.value=false}
  }
  watch([page,filters,revision],async ([currentPage,currentFilters],_,onCleanup)=>{
   const controller=new AbortController();
   const {signal}=controller;
   onCleanup(()=>controller.abort());
   loading.value=true;loadError.value='';
   try{
    const query=new URLSearchParams(currentFilters);
    query.set('page',currentPage);
    query.set('kind','non-shop');
    const output=await props.api('/workspace/costs?'+query,{signal});
    if(signal.aborted)return;
    const lastPage=Math.max(1,Math.ceil(output.count/output.pageSize));
    if(currentPage>lastPage){page.value=lastPage;return}
    report.value=output;
   }catch(e){if(!signal.aborted)loadError.value=e.message}
   finally{if(!signal.aborted)loading.value=false}
  },{immediate:true});
  return {money,report,month,nameId,page,revision,costDialog,loading,loadError,notice,costError,deleting,applyFilters,resetFilters,costChanged,deleteCost};
 },
 template:`<section class="costs-view">
  <section class="panel">
   <header class="cost-history-heading">
    <h2>非店铺运营成本</h2>
    <div class="cost-page-actions"><a href="#/cost-names?kind=non-shop">管理成本名称</a><button type="button" @click="costDialog.openEntry(month)">添加成本</button></div>
   </header>
   <form class="cost-filters" @submit.prevent="applyFilters">
    <label>成本月份<input v-model="month" type="month"></label>
    <label>成本名称<select v-model="nameId"><option value="">全部名称</option><option v-for="item in (report?.filters||[]).filter(item=>item.kind==='name')" :key="item.id" :value="item.id">{{item.label}}</option></select></label>
    <div class="cost-page-actions"><button type="submit">查询</button><button type="button" class="secondary" @click="resetFilters">清除筛选</button></div>
   </form>
   <p v-if="notice" role="status">{{notice}}</p>
   <p v-if="costError" class="error" role="alert">{{costError}}</p>
   <p v-if="loadError" class="error" role="alert">{{loadError}} <button class="text-button" type="button" @click="revision++">重试</button></p>
   <p v-else-if="loading" role="status">正在读取成本明细…</p>
   <template v-else-if="report">
    <div class="cost-total"><span>筛选结果成本合计</span> <strong>{{money(report.totalCents)}}</strong> <span>· {{report.count}} 笔</span></div>
    <p v-if="!report.items.length" class="empty">没有符合条件的成本记录</p>
    <div v-else class="data-scroll">
     <table class="cost-history-table">
      <thead><tr><th scope="col">成本名称</th><th scope="col">金额</th><th scope="col">成本日期</th><th scope="col">报销凭据</th><th scope="col">录入人</th><th scope="col">操作</th></tr></thead>
      <tbody><tr v-for="cost in report.items" :key="cost.id">
       <td>{{cost.name}}</td><td>{{money(cost.amountCents)}}</td><td>{{cost.costDate||'未指定'}}</td>
       <td><CostReceiptButton :cost="cost" kind="non-shop" @preview="costDialog.viewReceipt($event)"/></td><td>{{cost.createdBy}}</td>
       <td><div class="cost-row-actions"><button type="button" class="text-button" @click="costDialog.openEntry(month,null,cost)">修改</button><button type="button" class="text-button danger" :disabled="deleting" @click="deleteCost(cost)">删除</button></div></td>
      </tr></tbody>
     </table>
    </div>
   </template>
   <Pagination v-if="report&&report.count>report.pageSize" :page="page" :page-size="report.pageSize" :total="report.count" :loading="loading" @change="page=$event"/>
   <OperatingCostDialog ref="costDialog" :api="api" kind="non-shop" @changed="costChanged"/>
  </section>
 </section>`
};
