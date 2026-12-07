import {ref,computed,watch,onUnmounted} from 'vue/dist/vue.esm-bundler.js';
import {settlementMoney} from '../lib/settlement.js';

const progressLabels={queued:'等待处理',reading:'正在读取账单',matching:'正在匹配订单',ready:'核对完成',saving:'正在入账',done:'导入完成',conflict:'需要复核',failed:'处理失败'};

export default {
 props:['api','shopLabel','revisions'],emits:['imported'],
 setup(props,{emit}){
  const file=ref(null),input=ref(null),job=ref(null),error=ref(''),sending=ref(false),loading=ref(false);
  const active=computed(()=>['queued','reading','matching','saving'].includes(job.value?.state));
  let disposed=false,reads=0,lastDone='';
  function accept(next){
   if(next&&job.value?.id===next.id&&job.value.version>next.version)return;
   job.value=next;
   if(next?.state==='done'&&lastDone!==next.id){
    lastDone=next.id;
    emit('imported');
   }
  }
  async function readJob(){
   const serial=++reads;loading.value=true;
   try{
    const next=await props.api('/workspace/settlements/job');
    if(!disposed&&serial===reads){accept(next);error.value=''}
   }catch(e){if(!disposed&&serial===reads)error.value=e.message}
   finally{if(!disposed&&serial===reads)loading.value=false}
  }
  watch(()=>props.revisions,()=>{void readJob()},{immediate:true});
  async function send(action){
   if(sending.value||active.value)return;
   if(action==='preview'&&!file.value||action==='import'&&(!job.value?.result?.canImport||job.value.state!=='ready'))return;
   sending.value=true;error.value='';
   const options={method:'POST'};
   let path='/workspace/settlements/'+action;
   if(action==='preview'){options.body=new FormData();options.body.set('file',file.value)}
   else path+='?'+new URLSearchParams({job:job.value.id});
   try{
    const next=await props.api(path,options);
    if(disposed)return;
    ++reads;loading.value=false;accept(next);
    if(action==='preview'){file.value=null;if(input.value)input.value.value=''}
    // A short job can publish its final revision before the POST response arrives.
    await readJob();
   }catch(e){if(!disposed)error.value=e.message}
   finally{if(!disposed)sending.value=false}
  }
  onUnmounted(()=>{disposed=true});
  return {file,input,job,error,sending,loading,active,readJob,send,progressLabels,money:settlementMoney};
 },
 template:`<section class="panel settlement-import">
  <h2>导入 TikTok 结算账单</h2>
  <form class="settlement-form" @submit.prevent="send('preview')">
   <label class="settlement-file">结算文件（.xlsx）<input ref="input" type="file" accept=".xlsx" :disabled="active||sending" @change="file=$event.target.files[0]||null"></label>
   <button type="submit" :disabled="!file||active||sending||loading">读取并核对</button>
  </form>
  <p v-if="error" class="error" role="alert">{{error}} <button type="button" class="text-button" @click="readJob">刷新任务状态</button></p>
  <div v-if="job" class="settlement-preview" :aria-busy="active">
   <div class="settlement-job-heading" role="status"><strong>{{progressLabels[job.state]||job.state}}</strong><span>{{job.filename}}</span><button v-if="active" class="text-button" type="button" :disabled="loading" @click="readJob">刷新进度</button></div>
   <p v-if="job.message&&job.message!==progressLabels[job.state]">{{job.message}}</p>
   <template v-if="job.result">
    <p v-if="job.shopId">匹配店铺 {{shopLabel(job.accountId,job.shopId,'')||job.shopId}}</p>
    <p v-if="job.result.from">结算日期 {{job.result.from}} 至 {{job.result.to}}</p>
    <dl class="settlement-import-counts">
     <div><dt>订单数</dt><dd>{{job.result.orders}}</dd></div><div><dt>已匹配</dt><dd>{{job.result.matched}}</dd></div><div><dt>待匹配</dt><dd>{{job.result.pending}}</dd></div>
     <div v-if="job.result.wrongShop"><dt>店铺不符</dt><dd>{{job.result.wrongShop}}</dd></div>
     <div><dt>新增结算单</dt><dd>{{job.result.newStatements}}</dd></div><div v-if="job.result.updatedStatements"><dt>更新结算单</dt><dd>{{job.result.updatedStatements}}</dd></div><div><dt>重复结算单</dt><dd>{{job.result.duplicateStatements}}</dd></div>
     <div v-if="job.result.newPayments"><dt>新增付款批次</dt><dd>{{job.result.newPayments}}</dd></div><div v-if="job.result.updatedPayments"><dt>更新付款批次</dt><dd>{{job.result.updatedPayments}}</dd></div><div v-if="job.result.ignoredPayments"><dt>无同店结算单的付款</dt><dd>{{job.result.ignoredPayments}}</dd></div>
    </dl>
    <div class="settlement-import-amount"><span>文件净结算 <b>{{money(job.result.net,job.result.currency)}}</b></span><span>本次新增 <b>{{money(job.result.newNet,job.result.currency)}}</b></span></div>
    <p v-if="job.result.ignoredPaymentIds?.length">已跳过未关联付款 ID：{{job.result.ignoredPaymentIds.join('、')}}</p>
    <ul v-if="job.result.conflicts?.length" class="settlement-conflicts"><li v-for="(reason,i) in job.result.conflicts" :key="i">{{reason}}</li></ul>
    <p v-if="job.state==='ready'&&job.result.canImport&&!job.result.newStatements&&!job.result.updatedStatements&&!job.result.newPayments&&!job.result.updatedPayments">账单已导入，没有新增流水。</p>
    <button v-else-if="job.state==='ready'&&job.result.canImport" type="button" :disabled="sending||file!=null" @click="send('import')">确认入账</button>
   </template>
  </div>
 </section>`
};
