import {computed,ref,watch} from 'vue/dist/vue.esm-bundler.js';
import {startAccountSync,syncAccountIds,syncStateLabel} from '../lib/order-sync-batch.js';

const scopeLabels={all:'全部订单',pending:'待处理订单',products:'店铺产品'};
const syncActions={all:'sync',pending:'sync-pending',products:'sync-products'};

export default {
 props:{mutate:Function,states:Object,statusErrors:Object,accounts:Array,visible:Boolean,showFull:Boolean,products:Boolean},
 setup(props){
  const errors=ref({}),pending=ref({}),attempted=ref({});
  const items=computed(()=>[...new Map(props.accounts.map(account=>[account.id,account])).values()]);
  const busy=computed(()=>Object.keys(pending.value).length>0);
  const jobs=computed(()=>Object.fromEntries(items.value.map(({id})=>[id,props.states[id]?.sync])));
  async function run(id,kind){
   if(pending.value[id])return;
   const stopping=kind==='stop-sync';
   const token=Symbol();
   pending.value[id]={token,label:stopping?'正在停止…':'正在启动…'};
   if(!stopping)attempted.value[id]=kind;
   delete errors.value[id];
   try{
    await props.mutate(id,(request,initialRead)=>stopping?
     request('/accounts/'+encodeURIComponent(id)+'/stop-sync',{method:'POST'}):
     startAccountSync(request,id,kind,initialRead));
   }catch(e){if(pending.value[id]?.token===token)errors.value[id]=e.message}
   finally{if(pending.value[id]?.token===token)delete pending.value[id]}
  }
  async function startAll(kind){
   if(busy.value)return;
   await Promise.all(syncAccountIds(props.accounts).map(id=>run(id,kind)));
  }
  function retryKind(id){
   if(jobs.value[id]?.state==='running')return '';
   if(errors.value[id]&&attempted.value[id])return attempted.value[id];
   return jobs.value[id]?.state==='failed'?syncActions[jobs.value[id].scope]:'';
  }
  watch(()=>syncAccountIds(props.accounts),ids=>{
   const allowed=new Set(ids);
   for(const items of [errors.value,pending.value,attempted.value]){
    for(const id of Object.keys(items))if(!allowed.has(id))delete items[id];
   }
  });
  return {items,busy,jobs,errors,pending,syncStateLabel,scopeLabels,syncActions,run,startAll,retryKind};
 },
 template:`<section v-show="visible" class="order-batch-sync" aria-label="订单网页同步">
  <div class="order-heading-actions">
   <button v-if="showFull&&!products" type="button" :disabled="busy||!items.length" @click="startAll('sync')">网页采集全部订单</button>
   <button v-if="!products" type="button" :class="{'secondary':!showFull}" :disabled="busy||!items.length" @click="startAll('sync-pending')">网页同步待处理订单</button>
   <button v-if="products" type="button" :disabled="busy||!items.length" @click="startAll('sync-products')">同步店铺产品</button>
   <span v-if="items.length>1" class="order-sync-scope">同步覆盖 {{items.length}} 个妙手账号</span>
  </div>
  <ul v-if="items.length" class="order-sync-accounts">
   <li v-for="account in items" :key="account.id">
    <div class="order-sync-account-row">
     <strong>{{account.name}}</strong>
     <span v-if="pending[account.id]">{{pending[account.id].label}}</span>
     <span v-else-if="errors[account.id]" class="failure">操作失败</span>
     <span v-else-if="jobs[account.id]">{{scopeLabels[jobs[account.id].scope]}} · {{syncStateLabel(jobs[account.id])}}</span>
     <span v-else-if="statusErrors[account.id]" class="failure">进度读取失败</span>
     <span v-else>暂无同步任务</span>
     <span v-if="jobs[account.id]?.pages">第 {{jobs[account.id].page}} / {{jobs[account.id].pages}} 页</span>
     <span v-if="jobs[account.id]?.collected">已采集 {{jobs[account.id].collected}} {{jobs[account.id].scope==='products'?'个商品':'个包裹'}}</span>
     <button v-if="retryKind(account.id)" type="button" class="text-button" :disabled="!!pending[account.id]" @click="run(account.id,retryKind(account.id))">重试</button>
     <button v-if="jobs[account.id]?.state==='running'&&syncActions[jobs[account.id].scope]" type="button" class="text-button" :disabled="!!pending[account.id]" @click="run(account.id,'stop-sync')">停止</button>
    </div>
    <small v-if="jobs[account.id]?.step&&jobs[account.id].state!=='completed'">{{jobs[account.id].group}} {{jobs[account.id].step}}</small>
    <small v-if="jobs[account.id]?.notice">{{jobs[account.id].notice}}</small>
    <small v-if="errors[account.id]||jobs[account.id]?.error||statusErrors[account.id]" class="failure">{{errors[account.id]||jobs[account.id]?.error||statusErrors[account.id]}}</small>
    <details v-if="jobs[account.id]?.errorDetail"><summary>查看失败详情</summary><pre class="sync-error-detail">{{jobs[account.id].errorDetail}}</pre></details>
   </li>
  </ul>
 </section>`
};
