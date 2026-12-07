import {computed, nextTick, onMounted, ref} from 'vue/dist/vue.esm-bundler.js';
import './users.css';

export default {
 props:['api','accounts','isAdmin'],
 setup(props){
  const users=ref([]), shops=ref([]), roles=ref([]), loading=ref(true), busy=ref(false), error=ref(''), formError=ref('');
  const dialog=ref(null), form=ref(null);
  const accountNames=computed(()=>new Map((props.accounts||[]).map(a=>[a.id,a.name])));
  const roleNames=computed(()=>new Map(roles.value.map(role=>[role.id,role.name])));
  const shopKey=shop=>JSON.stringify([shop.accountId,shop.shopId]);
  const shopName=shop=>shop.alias||shop.name||'店铺 '+shop.shopId;
  const shopNames=computed(()=>new Map(shops.value.map(shop=>[shopKey(shop),shopName(shop)])));
  const shopsByAccount=computed(()=>{
   const groups=new Map();
   for(const shop of shops.value){
    if(!groups.has(shop.accountId))groups.set(shop.accountId,[]);
    groups.get(shop.accountId).push(shop);
   }
   return [...groups];
  });
  const shopLabel=shop=>(accountNames.value.get(shop.accountId)||'妙手账号 '+shop.accountId)+' / '+(shopNames.value.get(shopKey(shop))||'店铺 '+shop.shopId);
  async function load(){
   try{
    const [userList,shopList,roleList]=await Promise.all([props.api('/users'),props.api('/users/shops'),props.api('/roles')]);
    users.value=userList;shops.value=shopList;roles.value=roleList.roles;
    error.value='';
   }
   catch(e){error.value=e.message}
   finally{loading.value=false}
  }
  async function edit(user){
   formError.value='';
   form.value={id:user?.id||0,username:user?.username||'',password:'',isAdmin:!!user?.isAdmin,roleId:user?.roleId||0,shops:(user?.shops||[]).map(shopKey)};
   await nextTick();
   dialog.value?.showModal();
  }
  function close(){
   if(busy.value)return;
   dialog.value?.close();
   form.value=null;
  }
  async function save(){
   if(busy.value)return;
   busy.value=true;formError.value='';
   const {id,username,password,isAdmin,roleId,shops}=form.value;
   const assignedShops=isAdmin?[]:shops.map(key=>{
    const [accountId,shopId]=JSON.parse(key);
    return {accountId,shopId};
   });
   try{
    await props.api(id?'/users/'+id:'/users',{method:id?'PUT':'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({username,password,isAdmin,roleId:isAdmin?0:roleId,shops:assignedShops})});
    dialog.value?.close();
    form.value=null;
    await load();
   }catch(e){formError.value=e.message}
   finally{busy.value=false}
  }
  async function remove(user){
   if(busy.value||!window.confirm('删除用户「'+user.username+'」？该用户将退出工作台。'))return;
   busy.value=true;
   try{await props.api('/users/'+user.id,{method:'DELETE'});await load()}
   catch(e){error.value=e.message}finally{busy.value=false}
  }
  onMounted(load);
  return {users,roles,roleNames,loading,busy,error,formError,form,dialog,accountNames,shopsByAccount,shopKey,shopName,shopLabel,edit,save,close,remove};
 },
 template:`<section class="panel user-management"><header class="panel-heading"><h2>系统用户</h2><button type="button" :disabled="loading||busy||!!error" @click="edit()">添加用户</button></header>
 <p v-if="error" role="alert" class="failure">{{error}}</p><p v-if="loading">正在读取用户…</p>
 <div v-else class="users-table-wrap"><table><thead><tr><th>用户名</th><th>角色</th><th>可操作的店铺</th><th>操作</th></tr></thead>
 <tbody><tr v-for="u in users" :key="u.id"><td><strong>{{u.username}}</strong></td><td>{{u.isAdmin?'管理员':roleNames.get(u.roleId)||'未分配角色'}}</td><td>{{u.isAdmin?'全部店铺':u.shops.map(shopLabel).join('、')||'未分配'}}</td><td><div class="actions"><button type="button" class="secondary" :disabled="busy" @click="edit(u)">编辑</button><button type="button" class="text-button" :disabled="busy" @click="remove(u)">删除</button></div></td></tr></tbody></table></div>
 <dialog v-if="form" ref="dialog" @cancel.prevent="close" aria-labelledby="user-form-title"><form @submit.prevent="save"><h2 id="user-form-title">{{form.id?'编辑用户':'添加用户'}}</h2>
 <label>用户名<input v-model.trim="form.username" required maxlength="60" autocomplete="off" autofocus></label>
 <label>{{form.id?'新密码（留空保留原密码）':'密码'}}<input type="password" v-model="form.password" :required="!form.id" autocomplete="new-password"></label>
 <label v-if="isAdmin" class="check"><input v-model="form.isAdmin" type="checkbox">管理员</label>
 <p v-if="form.isAdmin">管理员可管理所有用户和妙手账户。</p>
 <template v-else>
  <label>员工角色<select v-model="form.roleId"><option :value="0">未分配角色</option><option v-for="role in roles" :key="role.id" :value="role.id">{{role.name}}</option></select></label>
  <fieldset v-for="[accountId, group] in shopsByAccount" :key="accountId">
   <legend>{{accountNames.get(accountId)||'妙手账号 '+accountId}}</legend>
   <label v-for="shop in group" :key="shopKey(shop)" class="check"><input v-model="form.shops" type="checkbox" :value="shopKey(shop)">{{shopName(shop)}}</label>
  </fieldset>
  <p v-if="!shopsByAccount.length">同步订单或店铺产品后，即可分配店铺。</p>
 </template>
 <p v-if="formError" class="failure" role="alert">{{formError}}</p><footer class="actions"><button type="button" class="secondary" :disabled="busy" @click="close">取消</button><button :disabled="busy">{{busy?'保存中…':'保存'}}</button></footer>
 </form></dialog></section>`
};
