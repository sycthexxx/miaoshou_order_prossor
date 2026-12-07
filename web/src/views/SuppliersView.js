import {ref,computed,watch,onUnmounted,inject} from 'vue/dist/vue.esm-bundler.js';
export default {props:['accounts','api'],setup(props){
 const can=inject('hasPermission',()=>true);
 const items=ref([]),query=ref(''),loading=ref(false),errors=ref([]);let serial=0;
 const filtered=computed(()=>items.value.filter(s=>JSON.stringify(s).toLowerCase().includes(query.value.toLowerCase())));
 async function load(){
  const ticket=++serial;
  items.value=[];errors.value=[];loading.value=true;
  const results=await Promise.all(props.accounts.map(async account=>{
   try{
    const suppliers=await props.api(`/accounts/${account.id}/suppliers`);
    return {suppliers:suppliers.map(supplier=>({...supplier,accountName:account.name}))};
   }catch(e){return {error:account.name+' · '+e.message}}
  }));
  if(ticket!==serial)return;
  items.value=results.flatMap(result=>result.suppliers||[]);
  errors.value=results.flatMap(result=>result.error?[result.error]:[]);
  loading.value=false;
 }
 watch(()=>props.accounts.map(account=>account.id).join(','),load,{immediate:true});
 onUnmounted(()=>serial++);
 return{can,filtered,query,loading,errors,load};
},template:`<section><div class="toolbar"><input v-model="query" placeholder="搜索卖家、货源 ID 或订单号"><button @click="load" :disabled="loading">{{loading?'读取中…':'刷新卖家名录'}}</button><a v-if="can('orders')" href="#/orders">前往订单记录指定卖家 →</a></div><p class="scope-note">从妙手订单出货信息提取；同一账户、平台和卖家账号合并为一位卖家。接口未提供独立卖家 ID，名称不是厂家认证身份。一个卖家可以对应多个货源和订单；关联货源由你在订单记录中指定。</p><div v-for="error in errors" :key="error" class="error" role="alert">{{error}}</div><article v-for="s in filtered" :key="s.id" class="purchase-card"><header><strong>{{s.name}}</strong><span>{{accounts.length>1?s.accountName+' · ':''}}{{s.platform}} · 本地编号 {{s.id}}</span><b>{{s.products.length}} 个指定货源 · {{s.orders.length}} 条来源记录</b></header><div class="supplier-detail"><h3>已指定货源</h3><p v-if="!s.products.length">尚未指定，可在订单记录中选择这位卖家。</p><p v-for="p in s.products" :key="p.source+'/'+p.site+'/'+p.productId">{{p.source}} · {{p.productId}}</p><details><summary>来源订单（{{s.orders.length}}）</summary><div class="data-scroll"><table><thead><tr><th>平台订单号</th><th>采购订单号</th><th>采集时间</th></tr></thead><tbody><tr v-for="o in s.orders" :key="o.packageId+'/'+o.purchaseNo"><td>{{o.orderNo||'—'}}</td><td>{{o.purchaseNo}}</td><td>{{o.capturedAt}}<details><summary>原始响应文件</summary>{{o.sourceFile}}</details></td></tr></tbody></table></div></details></div></article><div v-if="!filtered.length&&!loading&&!errors.length" class="empty">暂无卖家记录。更新后端后同步全部订单，系统会留存出货信息并提取卖家；只有待处理订单可能没有采购信息。</div></section>`};
