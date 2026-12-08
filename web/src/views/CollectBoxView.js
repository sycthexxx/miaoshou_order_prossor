import {onUnmounted,ref,watch} from 'vue/dist/vue.esm-bundler.js';
import Pagination from '../components/Pagination.js';

export function sourceHref(item){
 if(!item.sourceId)return '';
 if(item.sourceUrl){
  try{
   const url=new URL(item.sourceUrl);
   if(['http:','https:'].includes(url.protocol)&&!url.username&&!url.password)return url.href;
  }catch{}
 }
 if(item.source.toLowerCase()==='1688'&&/^\d+$/.test(item.sourceId))return 'https://detail.1688.com/offer/'+item.sourceId+'.html';
 return '';
}

export default {
 components:{Pagination},
 props:['api','accounts','canSync'],
 setup(props){
  const account=ref(''),state=ref(null),interval=ref(0),error=ref(''),notice=ref(''),busy=ref(false);
  const draft=ref(''),query=ref(''),duplicates=ref(false),publication=ref(''),page=ref(1);
  const records=ref(null),listError=ref(''),listLoading=ref(false);
  let timer=null;
  const endpoint=id=>'/accounts/'+encodeURIComponent(id)+'/collect-box';
  const when=seconds=>seconds?new Date(seconds*1000).toLocaleString('zh-CN'):'—';
  async function refresh(id){
   try{
    const data=await props.api(endpoint(id));
    if(account.value===id && data){state.value=data;return data}
   }catch(e){if(account.value===id)error.value=e.message}
  }
  watch(()=>props.accounts,accounts=>{
   if(!accounts?.some(a=>a.id===account.value))account.value=accounts?.[0]?.id||'';
  },{immediate:true});
  watch(account,()=>{page.value=1});
  watch([account,query,duplicates,publication,page,()=>state.value?.lastSuccess||0],async ([id,q,onlyDuplicates,publishState,pageNumber],_,onCleanup)=>{
   let current=true;
   onCleanup(()=>{current=false});
   records.value=null;
   listError.value='';
   listLoading.value=Boolean(id);
   if(!id)return;
   const params=new URLSearchParams({q,page:pageNumber,duplicates:onlyDuplicates?'1':'0',publication:publishState});
   try{
    const data=await props.api(endpoint(id)+'/items?'+params);
    if(current)records.value={...data,items:data.items.map(item=>({...item,sourceHref:sourceHref(item)}))};
   }catch(e){if(current)listError.value=e.message}
   finally{if(current)listLoading.value=false}
  },{immediate:true});
  watch(account,async id=>{
   clearInterval(timer);timer=null;state.value=null;error.value='';notice.value='';interval.value=0;
   if(!id)return;
   const data=await refresh(id);
   if(account.value!==id)return;
   if(data)interval.value=data.interval;
   timer=setInterval(()=>refresh(id),4000);
  },{immediate:true});
  onUnmounted(()=>{clearInterval(timer);account.value=''});
  async function update(method){
   const id=account.value;
   error.value='';notice.value='';busy.value=true;
   try {
    await props.api(endpoint(id),method==='POST'?{method}:{method,headers:{'Content-Type':'application/json'},body:JSON.stringify({interval:interval.value})});
    if(account.value===id){
     notice.value=method==='POST'?'已启动同步':'已保存自动同步设置';
     await refresh(id);
    }
   }catch(e){if(account.value===id)error.value=e.message}
   finally{busy.value=false}
  }
  function search(){page.value=1;query.value=draft.value.trim()}
  return {account,state,interval,error,notice,busy,update,when,draft,duplicates,publication,page,records,listError,listLoading,search};
 },
 template:`<section class="settlements"><section class="panel">
  <h2>妙手采集箱同步</h2>
  <p class="settlement-muted">读取所选账户 TikTok 采集箱的全部状态。已有记录按妙手记录 ID 更新，历史记录保留在本地。</p>
  <form class="settlement-filters" @submit.prevent="canSync && update('PUT')">
   <label>妙手账户<select v-model="account"><option value="" disabled>请选择账户</option><option v-for="item in accounts" :key="item.id" :value="item.id">{{item.name}}</option></select></label>
   <template v-if="canSync">
    <label>自动同步间隔（分钟，0 为关闭）<input v-model.number="interval" type="number" min="0" max="10080" step="1" required></label>
    <button type="submit" :disabled="busy||!account">保存自动设置</button>
    <button type="button" class="secondary" :disabled="busy||state?.running||!account" @click="update('POST')">{{state?.running?'同步中…':'立即同步'}}</button>
   </template>
  </form>
  <p v-if="canSync" class="settlement-muted">自动同步至少间隔 15 分钟。同步需要工作台中对应的妙手浏览器已打开并登录。</p>
  <p v-if="error" role="alert" class="error">{{error}}</p>
  <p v-if="state?.lastError" role="alert" class="error">{{state.lastError}}</p>
  <p v-if="notice" role="status">{{notice}}</p>
  <div v-if="state" class="settlement-metrics">
   <div><span>本地历史记录</span><b>{{state.stored}}</b></div>
   <div><span>最近成功</span><b>{{when(state.lastSuccess)}}</b><small v-if="state.lastSuccess">{{state.lastCount}} 条</small></div>
  </div>
 </section>
 <section v-if="account" class="panel">
  <h2>采集箱明细</h2>
  <p class="settlement-muted">同一妙手账户内，货源平台和货源商品 ID 相同的记录会标为重复。每条采集记录均保留。</p>
  <form class="settlement-filters" @submit.prevent="search">
   <label>商品搜索<input v-model="draft" type="search" placeholder="货源商品 ID、妙手记录 ID 或商品标题"></label>
   <label>记录范围<select v-model="duplicates" @change="page=1"><option :value="false">全部记录</option><option :value="true">仅看重复</option></select></label>
   <label>发布状态<select v-model="publication" @change="page=1"><option value="">全部状态</option><option value="published">已发布</option><option value="unpublished">未发布</option></select></label>
   <button type="submit">查询</button>
  </form>
  <p v-if="listError" role="alert" class="error">{{listError}}</p>
  <p v-else-if="listLoading" role="status">正在读取采集记录…</p>
  <p v-else-if="!records?.items.length" class="settlement-muted">没有符合条件的采集记录</p>
  <template v-else>
   <div class="data-scroll"><table class="settlement-table">
    <thead><tr><th>妙手记录 ID</th><th>商品标题</th><th>货源平台</th><th>货源商品 ID</th><th>归属账号</th><th>发布状态</th><th>发布店铺</th><th>采集时间</th><th>同货源记录数</th></tr></thead>
    <tbody><tr v-for="item in records.items" :key="item.id">
     <td>{{item.id}}</td><td>{{item.title||'—'}}</td><td>{{item.source||'—'}}</td>
     <td><a v-if="item.sourceHref" :href="item.sourceHref" target="_blank" rel="noopener noreferrer">{{item.sourceId}}</a><span v-else>{{item.sourceId||'—'}}</span></td>
     <td>{{item.owner||'—'}}</td>
     <td><strong v-if="item.published">已发布</strong><span v-else class="settlement-muted">未发布</span></td>
     <td>{{item.publishedShops}}</td><td>{{item.createdAt||'—'}}</td>
     <td><strong v-if="item.occurrences>1">重复 · {{item.occurrences}} 条</strong><span v-else>{{item.occurrences?'1 条':'—'}}</span></td>
    </tr></tbody>
   </table></div>
   <Pagination :total="records.total" :page="page" :page-size="records.pageSize" @change="page=$event"/>
  </template>
 </section></section>`
};
