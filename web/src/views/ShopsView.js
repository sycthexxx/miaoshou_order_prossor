import {computed,onMounted,ref} from 'vue/dist/vue.esm-bundler.js';
import './users.css';

export default {
 props:['api','accounts'],
 setup(props){
  const shops=ref([]),loading=ref(true),error=ref(''),notice=ref('');
  const editing=ref(null),alias=ref(''),saving=ref(false);
  const names=computed(()=>new Map(props.accounts.map(a=>[a.id,a.name])));
  const key=shop=>JSON.stringify([shop.accountId,shop.shopId]);
  async function load(){
   loading.value=true;error.value='';
   try{shops.value=await props.api('/users/shops')}
   catch(e){error.value=e.message}
   finally{loading.value=false}
  }
  function edit(shop){
   editing.value=key(shop);alias.value=shop.alias||'';error.value='';notice.value='';
  }
  async function save(shop){
   if(saving.value)return;
   saving.value=true;error.value='';
   try{
    const result=await props.api('/users/shops/alias',{
     method:'PUT',headers:{'Content-Type':'application/json'},
     body:JSON.stringify({accountId:shop.accountId,shopId:shop.shopId,alias:alias.value})
    });
    shop.alias=result.alias;
    editing.value=null;
    notice.value=result.alias?'别名已保存':'别名已清空';
   }catch(e){error.value=e.message}
   finally{saving.value=false}
  }
  onMounted(load);
  return {shops,loading,error,notice,editing,alias,saving,names,key,load,edit,save};
 },
 template:`<section class="panel user-management shop-management">
  <header><h2>店铺列表</h2></header>
  <p v-if="error" class="failure" role="alert">{{error}}</p>
  <p v-if="notice" role="status">{{notice}}</p>
  <p v-if="loading" role="status">正在读取店铺…</p>
  <div v-else-if="shops.length" class="users-table-wrap">
   <table><thead><tr><th scope="col">妙手账号</th><th scope="col">店铺名称</th><th scope="col">店铺 ID</th><th scope="col">别名</th><th scope="col">操作</th></tr></thead>
   <tbody><tr v-for="shop in shops" :key="key(shop)">
    <td>{{names.get(shop.accountId)||'妙手账号 '+shop.accountId}}</td><td>{{shop.name||'—'}}</td><td>{{shop.shopId}}</td>
    <td v-if="editing===key(shop)" colspan="2">
     <form class="shop-alias-form" @submit.prevent="save(shop)">
      <input v-model="alias" :aria-label="'店铺别名 '+shop.shopId" placeholder="留空使用原名" maxlength="60" :disabled="saving">
      <button :disabled="saving">{{saving?'保存中…':'保存'}}</button>
      <button type="button" class="text-button" :disabled="saving" @click="editing=null">取消</button>
     </form>
    </td>
    <template v-else><td>{{shop.alias||'—'}}</td><td><button type="button" class="secondary" :disabled="editing!==null" @click="edit(shop)">修改别名</button></td></template>
   </tr></tbody></table>
  </div>
  <button v-else-if="error" type="button" class="secondary" @click="load">重试</button>
  <p v-else>暂无店铺。同步订单或店铺产品后，这里会显示店铺。</p>
 </section>`
};
