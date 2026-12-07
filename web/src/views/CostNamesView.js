import {onMounted,onUnmounted,ref} from 'vue/dist/vue.esm-bundler.js';
import './costs.css';
import './settlements.css';

const path='/workspace/cost-names';
const kinds=[['shop','店铺运营成本'],['non-shop','非店铺运营成本']];
export default {
 props:{api:Function,isAdmin:Boolean},
 setup(props){
  function kindFromHash(){
   const [route,query]=location.hash.split('?');
   if(route!=='#/cost-names')return '';
   return props.isAdmin&&new URLSearchParams(query).get('kind')==='non-shop'?'non-shop':'shop';
  }
  const kind=ref(kindFromHash()||'shop'),names=ref([]),name=ref(''),busy=ref(true),error=ref(''),notice=ref('');
  const scopedPath=(id='')=>path+(id?'/'+id:'')+'?'+new URLSearchParams({kind:kind.value});
  async function run(action){
   busy.value=true;error.value='';notice.value='';
   try{await action()}
   catch(e){error.value=e.message}
   finally{busy.value=false;readKind()}
  }
  async function load(){
   names.value=await props.api(scopedPath());
  }
  function readKind(){
   const next=kindFromHash();
   if(busy.value||!next||next===kind.value)return;
   kind.value=next;names.value=[];name.value='';
   return run(load);
  }
  function chooseKind(next){
   location.hash=next==='non-shop'?'#/cost-names?kind=non-shop':'#/cost-names';
  }
  async function change(id){
   if(busy.value)return;
   await run(async ()=>{
    if(id){
     await props.api(scopedPath(id),{method:'DELETE'});
    }else{
     await props.api(path,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({name:name.value,kind:kind.value})});
     name.value='';
    }
    await load();
   });
  }
  async function saveSettings(entry){
   if(busy.value||kind.value!=='shop')return;
   await run(async ()=>{
    await props.api(scopedPath(entry.id),{method:'PATCH',headers:{'Content-Type':'application/json'},
     body:JSON.stringify({allowEmployee:entry.allowEmployee,allowShop:entry.allowShop})});
    notice.value='关联设置已保存';
   });
  }
  onMounted(()=>{
   window.addEventListener('hashchange',readKind);
   run(load);
  });
  onUnmounted(()=>window.removeEventListener('hashchange',readKind));
  return {kinds,kind,name,names,busy,error,notice,chooseKind,change,saveSettings};
 },
 template:`<section class="costs-view">
  <section class="panel">
   <header class="cost-history-heading"><h2>成本名称管理</h2></header>
   <div v-if="isAdmin" class="settlement-tabs" role="group" aria-label="成本类别">
    <button v-for="[id,label] in kinds" :key="id" type="button" :aria-pressed="id===kind" :disabled="busy" @click="chooseKind(id)">{{label}}</button>
   </div>
   <form class="cost-entry-form" @submit.prevent="change()">
    <label>成本名称<input v-model.trim="name" maxlength="80" required :disabled="busy"></label>
    <button type="submit" :disabled="busy||!name">添加名称</button>
   </form>
   <p v-if="error" class="error" role="alert">{{error}}</p>
   <p v-else-if="!busy&&!names.length" class="empty">暂无成本名称</p>
   <p v-if="notice" role="status">{{notice}}</p>
   <ul v-if="names.length" class="cost-name-list">
    <li v-for="entry in names" :key="entry.id">
     <span>{{entry.name}}</span>
     <div class="cost-name-settings">
      <template v-if="kind==='shop'">
       <label><input v-model="entry.allowEmployee" type="checkbox" :disabled="busy">允许关联员工（全部店铺）</label>
       <label><input v-model="entry.allowShop" type="checkbox" :disabled="busy">允许关联指定店铺</label>
       <button type="button" class="secondary" :disabled="busy" @click="saveSettings(entry)">保存设置</button>
      </template>
      <button type="button" class="text-button" :disabled="busy" :aria-label="'删除 '+entry.name" @click="change(entry.id)">删除</button>
     </div>
    </li>
   </ul>
  </section>
 </section>`
};
