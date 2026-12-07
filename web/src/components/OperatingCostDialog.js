import {computed,onUnmounted,ref} from 'vue/dist/vue.esm-bundler.js';
import '../views/costs.css';

const receiptURL=(entry,file,kind)=>'/api/workspace/costs/'+entry.id+'/receipt?'+new URLSearchParams({file:file.id,kind});
const monthFormat=new Intl.DateTimeFormat('sv-SE',{timeZone:'Asia/Shanghai',year:'numeric',month:'2-digit'});
const receiptTypes=['application/pdf','image/png','image/jpeg','image/gif'];

export default {
 props:{api:Function,shopLabel:Function,kind:{type:String,default:'shop'}},
 emits:['changed','open-change'],
 setup(props,{emit,expose}){
  const name=ref(''),amount=ref(''),costDate=ref(''),dayOfMonth=ref(''),period=ref('month'),receiptInput=ref(null);
  const dialog=ref(null),nameOptions=ref([]),optionsLoading=ref(false),saving=ref(false),saveError=ref('');
  const scope=ref(null),editing=ref(null),shopIndex=ref(-1);
  const receipts=ref([]),receiptError=ref(''),dragging=ref(false),removedReceipts=ref([]);
  const receiptDialog=ref(null),viewedEntry=ref(null),viewedReceiptId=ref(0);
  let nextReceipt=0,dragDepth=0,optionsRequest=0;
  const viewedReceipt=computed(()=>{
   const entry=viewedEntry.value;
   const file=entry?.receipts.find(r=>r.id===viewedReceiptId.value);
   return file?receiptURL(entry,file,props.kind):'';
  });
  const selectedShop=computed(()=>scope.value?.row?.shopRefs?.[shopIndex.value]);
  const isEmployeeRow=computed(()=>/^\d+$/.test(scope.value?.row?.key||''));
  const shopScope=computed(()=>editing.value?!!editing.value.shopId:!!selectedShop.value);
  const settings=computed(()=>nameOptions.value.find(option=>option.name===name.value));
  const nonShop=props.kind==='non-shop';
  const originalName=computed(()=>editing.value?.name);
  const canUseName=computed(()=>name.value===originalName.value||!!settings.value&&
   (nonShop||(shopScope.value?settings.value.allowShop:settings.value.allowEmployee)));
  const daysInMonth=computed(()=>{
   if(!scope.value)return [];
   const [year,month]=scope.value.month.split('-').map(Number);
   const lastDay=new Date(Date.UTC(year,month,0)).getUTCDate();
   return Array.from({length:lastDay},(_,index)=>String(index+1).padStart(2,'0'));
  });
  const savedDate=computed(()=>{
   if(nonShop)return period.value==='none'?'':costDate.value;
   if(!dayOfMonth.value)return scope.value?.month||'';
   return daysInMonth.value.includes(dayOfMonth.value)?scope.value.month+'-'+dayOfMonth.value:'';
  });
  const canSubmit=computed(()=>!saving.value&&!optionsLoading.value&&!!name.value&&!!amount.value&&!receiptError.value&&canUseName.value&&
   (nonShop||!!editing.value||isEmployeeRow.value||shopScope.value)&&(!!savedDate.value||(nonShop&&period.value==='none')));
  function changePeriod(event){
   const value=event.target.value;
   if(value==='month')costDate.value=costDate.value.slice(0,7)||scope.value.month;
   else if(value==='day')costDate.value=(costDate.value.slice(0,7)||scope.value.month)+'-01';
   period.value=value;
  }
  function removeUpload(id){
   const item=receipts.value.find(item=>item.id===id);
   if(item?.preview)URL.revokeObjectURL(item.preview);
   receipts.value=receipts.value.filter(item=>item.id!==id);
  }
  function clearReceipts(){
   for(const item of receipts.value)if(item.preview)URL.revokeObjectURL(item.preview);
   receipts.value=[];receiptError.value='';
   if(receiptInput.value)receiptInput.value.value='';
  }
  function chooseReceipts(files){
   if(saving.value||!files?.length)return;
   const incoming=Array.from(files);
   if(receiptInput.value)receiptInput.value.value='';
   if(incoming.some(file=>!(receiptTypes.includes(file.type)||(!file.type&&/\.pdf$/i.test(file.name)))||!file.size||file.size>10*1024*1024)){
    receiptError.value='请选择单份 10 MB 以内的 PDF、PNG、JPEG 或 GIF 文件';
    return;
   }
   receiptError.value='';
   for(const file of incoming)receipts.value.push({id:++nextReceipt,file,preview:file.type.startsWith('image/')?URL.createObjectURL(file):''});
  }
  function toggleRemoval(id){
   removedReceipts.value=removedReceipts.value.includes(id)?removedReceipts.value.filter(value=>value!==id):[...removedReceipts.value,id];
  }
  function viewReceipt(entry,file=entry.receipts[0]){
   viewedEntry.value=entry;viewedReceiptId.value=file.id;
   receiptDialog.value.showModal();
  }
  function enterDrop(event){
   if(saving.value||!event.dataTransfer?.types.includes('Files'))return;
   dragDepth++;
   dragging.value=true;
  }
  function leaveDrop(){
   dragDepth=Math.max(0,dragDepth-1);
   dragging.value=dragDepth>0;
  }
  function dropReceipt(event){
   dragDepth=0;dragging.value=false;
   chooseReceipts(event.dataTransfer?.files);
  }
  onUnmounted(clearReceipts);
  async function openEntry(month,row=null,entry=null){
   const ticket=++optionsRequest;
   scope.value={month:month||monthFormat.format(new Date()),row};editing.value=entry;
   shopIndex.value=isEmployeeRow.value?-1:0;
   name.value=entry?.name||'';
   amount.value=entry?(entry.amountCents/100).toFixed(2):'';
   period.value=entry?(entry.costDate?(entry.costDate.length===10?'day':'month'):'none'):'month';
   costDate.value=entry?.costDate||scope.value.month;
   dayOfMonth.value=entry?.costDate?.slice(8)||'';
   nameOptions.value=[];
   saveError.value='';optionsLoading.value=true;removedReceipts.value=[];
   clearReceipts();
   dialog.value.showModal();
   emit('open-change',true);
   try{
    const options=await props.api('/workspace/cost-names?'+new URLSearchParams({kind:props.kind}));
    if(ticket===optionsRequest)nameOptions.value=options;
   }catch(e){if(ticket===optionsRequest)saveError.value=e.message}
   finally{if(ticket===optionsRequest)optionsLoading.value=false}
  }
  function closeEntry(){
   if(saving.value)return;
   optionsRequest++;dialog.value.close();clearReceipts();dragDepth=0;dragging.value=false;
   emit('open-change',false);
  }
  async function submit(){
   if(!canSubmit.value)return;
   saving.value=true;saveError.value='';
   const entry=editing.value;
   try{
    const body=new FormData();
    body.set('name',name.value);
    body.set('amount',amount.value);
    body.set('kind',props.kind);
    body.set('costDate',savedDate.value);
    const shop=entry||selectedShop.value;
    const employeeId=entry?.employeeId||(!shop&&isEmployeeRow.value?scope.value.row.key:'');
    if(employeeId)body.set('employeeId',String(employeeId));
    if(shop?.shopId){
     body.set('accountId',shop.accountId);
     body.set('shopId',shop.shopId);
    }
    for(const item of receipts.value)body.append('receipt',item.file);
    for(const id of removedReceipts.value)body.append('removeReceiptId',String(id));
    await props.api('/workspace/costs'+(entry?'/'+entry.id:''),{method:entry?'PUT':'POST',body});
    saving.value=false;closeEntry();
    emit('changed',entry?'成本已修改':'成本已添加');
   }catch(e){saveError.value=e.message}
   finally{saving.value=false}
  }
  expose({openEntry,viewReceipt});
  return {name,amount,costDate,dayOfMonth,daysInMonth,period,changePeriod,nonShop,scope,isEmployeeRow,shopIndex,receiptInput,receipts,receiptError,dragging,enterDrop,leaveDrop,dropReceipt,
   chooseReceipts,removeUpload,toggleRemoval,saving,saveError,submit,canSubmit,canUseName,receiptTypes,receiptDialog,viewedEntry,viewedReceiptId,
   viewedReceipt,viewReceipt,dialog,closeEntry,editing,removedReceipts,nameOptions,optionsLoading};
 },
 template:`<dialog ref="dialog" class="cost-entry-dialog" aria-labelledby="cost-entry-title" @cancel.prevent="closeEntry">
   <header class="cost-history-heading"><h2 id="cost-entry-title">{{editing?'修改成本':'添加成本'}}</h2><button type="button" class="secondary" :disabled="saving" @click="closeEntry">关闭</button></header>
   <template v-if="scope">
   <p v-if="scope.row" class="settlement-muted">{{scope.month}} · {{scope.row.label}}<template v-if="scope.row.shops?.length">（{{scope.row.shops.join('、')}}）</template></p>
   <form class="cost-entry-form" @submit.prevent="submit">
    <label>成本名称<select v-model="name" required :disabled="saving||optionsLoading">
     <option value="" disabled>请选择成本名称</option>
     <option v-if="editing&&!nameOptions.some(option=>option.name===editing.name)" :value="editing.name">{{editing.name}}（原记录）</option>
     <option v-for="option in nameOptions" :key="option.id" :value="option.name">{{option.name}}</option>
    </select></label>
    <label>金额（CNY）<input v-model="amount" type="text" inputmode="decimal" pattern="[0-9]{1,12}([.][0-9]{1,2})?" required :disabled="saving"></label>
    <label v-if="!nonShop">成本日期（{{scope.month}}）
     <select v-model="dayOfMonth" aria-label="成本日期（日）" :disabled="saving">
      <option value="">按月记录</option>
      <option v-for="day in daysInMonth" :key="day" :value="day">{{Number(day)}} 日</option>
     </select>
    </label>
    <template v-else>
     <label>成本日期<select aria-label="成本日期" :value="period" :disabled="saving" @change="changePeriod"><option value="month">按月</option><option value="day">按日</option><option value="none">不指定</option></select></label>
     <label v-if="period==='day'">具体日期<input v-model="costDate" type="date" required :disabled="saving"></label>
     <label v-if="period==='month'">成本月份<input v-model="costDate" type="month" required :disabled="saving"></label>
    </template>
    <label v-if="isEmployeeRow&&!editing&&scope.row.shopRefs?.length">关联范围<select v-model="shopIndex" :disabled="saving">
     <option :value="-1">员工全部店铺</option>
     <option v-for="(shop,index) in scope.row.shopRefs" :key="shop.accountId+'/'+shop.shopId" :value="index">{{shopLabel(shop.accountId,shop.shopId)||'店铺 '+shop.shopId}}</option>
    </select></label>
    <p v-if="!optionsLoading&&!nameOptions.length&&!editing" class="settlement-muted">请先在「成本名称管理」添加名称。</p>
    <p v-else-if="name&&!optionsLoading&&!canUseName" class="error" role="alert">该成本名称未启用此关联范围，请更换名称或到成本名称管理调整。</p>
    <div class="cost-receipt-field">
     <span class="cost-receipt-label">报销凭据（可选）</span>
     <div class="cost-receipt-drop" :class="{dragging}" @dragenter.prevent="enterDrop" @dragover.prevent @dragleave.prevent="leaveDrop" @drop.prevent="dropReceipt">
      <input ref="receiptInput" type="file" :accept="['.pdf',...receiptTypes].join(',')" multiple hidden :disabled="saving" @change="chooseReceipts($event.target.files)">
      <div class="cost-receipt-copy">
       <strong>拖放报销凭据到这里</strong>
       <small>可多选 PDF、PNG、JPEG 或 GIF，单份最大 10 MB</small>
      </div>
      <button type="button" class="secondary" :disabled="saving" @click="receiptInput.click()">选择文件</button>
     </div>
     <ul v-if="receipts.length||editing?.receipts?.length" class="cost-receipt-files">
      <li v-for="file in editing?.receipts" :key="'saved-'+file.id" :class="{removed:removedReceipts.includes(file.id)}">
       <button type="button" class="text-button" @click="viewReceipt(editing,file)">{{file.name}}</button>
       <button type="button" class="text-button danger" :disabled="saving" @click="toggleRemoval(file.id)">{{removedReceipts.includes(file.id)?'撤销移除':'移除'}}</button>
      </li>
      <li v-for="item in receipts" :key="'new-'+item.id">
       <img v-if="item.preview" :src="item.preview" alt="报销凭据预览">
       <span>{{item.file.name}}</span>
       <button type="button" class="text-button danger" :disabled="saving" @click="removeUpload(item.id)">移除</button>
      </li>
     </ul>
     <p v-if="receiptError" class="error" role="alert">{{receiptError}} <button type="button" class="text-button" @click="receiptError=''">清除提示</button></p>
    </div>
    <div class="cost-form-actions"><button type="submit" :disabled="!canSubmit">{{saving?'保存中…':'保存成本'}}</button></div>
   </form>
   <p v-if="saveError" class="error" role="alert">{{saveError}}</p>
   </template>
   </dialog>
   <dialog ref="receiptDialog" class="cost-entry-dialog cost-receipt-dialog" aria-labelledby="cost-receipt-title" @close="viewedEntry=null">
    <header class="cost-history-heading">
     <h2 id="cost-receipt-title">报销凭据</h2>
     <div class="cost-page-actions"><a v-if="viewedReceipt" :href="viewedReceipt" download>下载原件</a><button type="button" class="secondary" autofocus @click="receiptDialog.close()">关闭</button></div>
    </header>
    <label v-if="viewedEntry?.receipts.length>1" class="cost-receipt-switch">凭据文件<select aria-label="凭据文件" v-model="viewedReceiptId"><option v-for="(file,index) in viewedEntry.receipts" :key="file.id" :value="file.id">{{index+1}}. {{file.name}}</option></select></label>
    <iframe v-if="viewedReceipt" :src="viewedReceipt" title="报销凭据预览"></iframe>
   </dialog>
 `
};
