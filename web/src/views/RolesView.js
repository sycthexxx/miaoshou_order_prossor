import {computed,nextTick,onMounted,ref} from 'vue/dist/vue.esm-bundler.js';
import './users.css';

export default {
 props:['api','can','menuItems','accountSections'],
 setup(props){
  const roles=ref([]),permissions=ref([]),form=ref(null),dialog=ref(null);
  const loading=ref(true),busy=ref(false),error=ref(''),formError=ref('');
  const groups=computed(()=>{
   const catalog=new Map(permissions.value.map(permission=>[permission.id,permission]));
   const menuLabels=new Map(props.menuItems.flatMap(item=>(item.children||[item]).map(page=>[page.id,page.label])));
   const used=new Set();
   const menuGroups=props.menuItems.map(item=>{
    const items=new Map(),adminOnly=[];
    function add(id,label,hint){
     if(!catalog.has(id))return;
     used.add(id);
     const row=items.get(id);
     if(row){
      row.label+='、'+label;
      if(hint)row.hint=hint;
     }else items.set(id,{id,label,hint});
    }
    for(const page of item.children||[item]){
     if(page.adminOnly){
      adminOnly.push(page.label);
     }else if(page.id==='accounts'){
      for(const section of props.accountSections)add(section.permission,page.label+' · '+section.label);
     }else if(page.anyOf){
      for(const id of page.anyOf)add(id,page.label+(id==='settlements'?'（查看汇总）':id==='settlement-import'?'（导入账单）':''));
     }else if(page.requires){
      const [permission,...dependencies]=page.requires;
      add(permission,page.label,'打开「'+page.label+'」还需「'+dependencies.map(id=>menuLabels.get(id)).join('」和「')+'」权限。');
     }else{
      add(page.permission||page.id,page.label);
     }
    }
    if(item.id==='order-processing'&&catalog.has('sync'))add('sync',catalog.get('sync').label);
    return {label:item.label,items:[...items.values()],adminOnly};
   });
   const resources=permissions.value.filter(p=>['desktop','host-metrics'].includes(p.id));
   for(const option of resources)used.add(option.id);
   return [...menuGroups,{label:'浏览器与资源',items:resources},{label:'其他功能',items:permissions.value.filter(p=>!used.has(p.id))}]
    .filter(group=>group.items.length||group.adminOnly?.length);
  });
  const labels=computed(()=>new Map(groups.value.flatMap(group=>group.items.map(item=>[item.id,item.label]))));
  async function load(){
   loading.value=true;
   try{
    const result=await props.api('/roles');
    roles.value=result.roles;
    permissions.value=result.permissions;
    error.value='';
   }catch(e){error.value=e.message}
   finally{loading.value=false}
  }
  async function edit(role){
   form.value={id:role?.id||0,name:role?.name||'',permissions:[...(role?.permissions||[])]};
   formError.value='';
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
   busy.value=true;
   formError.value='';
   const {id,name,permissions:selected}=form.value;
   try{
    await props.api(id?'/roles/'+id:'/roles',{method:id?'PUT':'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({name,permissions:selected})});
    dialog.value?.close();
    form.value=null;
    await load();
   }catch(e){formError.value=e.message}
   finally{busy.value=false}
  }
  onMounted(load);
  return {roles,labels,groups,form,dialog,loading,busy,error,formError,edit,close,save};
 },
 template:`<section class="panel user-management">
  <header class="panel-heading"><h2>权限管理</h2><button type="button" :disabled="loading||busy||!!error" @click="edit()">新建角色</button></header>
  <p v-if="error" class="failure" role="alert">{{error}}</p>
  <p v-if="loading" role="status">正在读取角色…</p>
  <div v-else class="users-table-wrap"><table>
   <thead><tr><th scope="col">角色</th><th scope="col">权限</th><th scope="col">操作</th></tr></thead>
   <tbody>
    <tr><th scope="row">管理员</th><td>全部权限</td><td>内置</td></tr>
    <tr v-for="role in roles" :key="role.id">
     <th scope="row">{{role.name}}</th>
     <td>{{role.permissions.map(id=>labels.get(id)).filter(Boolean).join('；')||'无功能权限'}}</td>
     <td><button class="secondary" type="button" :disabled="busy" @click="edit(role)">编辑</button></td>
    </tr>
   </tbody>
  </table></div>
  <dialog v-if="form" ref="dialog" class="role-editor" @cancel.prevent="close" aria-labelledby="role-form-title">
   <form @submit.prevent="save">
    <h2 id="role-form-title">{{form.id?'编辑角色':'新建角色'}}</h2>
    <label>角色名称<input v-model.trim="form.name" required maxlength="40" autofocus></label>
    <fieldset v-for="group in groups" :key="group.label" class="role-permissions">
     <legend>{{group.label}}</legend>
     <label v-for="p in group.items" :key="p.id" class="check permission-option" :class="{'permission-wide':p.hint}">
      <input v-model="form.permissions" type="checkbox" :value="p.id" :disabled="!can(p.id)">
      <span>{{p.label}}<small v-if="p.hint">{{p.hint}}</small></span>
     </label>
     <p v-for="label in group.adminOnly" :key="label" class="permission-admin">{{label}}（仅管理员）</p>
    </fieldset>
    <p v-if="formError" class="failure" role="alert">{{formError}}</p>
    <footer class="actions"><button type="button" class="secondary" :disabled="busy" @click="close">取消</button><button :disabled="busy">{{busy?'保存中…':'保存'}}</button></footer>
   </form>
  </dialog>
 </section>`
};
