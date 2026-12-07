import {computed,onMounted,ref} from 'vue/dist/vue.esm-bundler.js';

const deliveryStatus={
 sent:'已发送',
 sending:'发送中',
 claimed:'发送结果待确认',
 failed:'发送失败'
};

export default {
 props:['api'],
 setup(props){
  const settings=ref(null),webhook=ref(''),saving=ref(false),sending=ref(false),error=ref(''),notice=ref('');
  const url='/workspace/gmv-notifications';
  const invalidTimes=computed(()=>{
   const times=settings.value?.times||[];
   return !times.length||times.some(time=>!time)||new Set(times).size!==times.length;
  });

  async function load(){
   error.value='';
   try{settings.value=await props.api(url)}
   catch(e){error.value=e.message}
  }

  function addTime(){
   const times=settings.value.times;
   const available=['07:00','12:00','18:00'].find(time=>!times.includes(time));
   times.push(available||'');
  }

  async function save(){
   if(saving.value||sending.value||invalidTimes.value)return;
   const {enabled,times}=settings.value;
   saving.value=true;
   error.value='';
   notice.value='';
   try{
    settings.value=await props.api(url,{
     method:'PUT',
     headers:{'Content-Type':'application/json'},
     body:JSON.stringify({enabled,times,webhook:webhook.value.trim()})
    });
    webhook.value='';
    notice.value='飞书通知设置已保存';
   }catch(e){error.value=e.message}
   finally{saving.value=false}
  }

  async function sendNow(){
   if(!settings.value?.configured||sending.value||saving.value)return;
   sending.value=true;
   error.value='';
   notice.value='';
   try{
    const result=await props.api(url+'/send',{method:'POST'});
    settings.value.last=result.last;
    notice.value='GMV 卡片已发送到飞书群';
   }catch(e){
    error.value=e.message;
    try{settings.value.last=(await props.api(url)).last}catch{}
   }finally{sending.value=false}
  }

  onMounted(load);
  return {settings,webhook,saving,sending,error,notice,invalidTimes,deliveryStatus,addTime,save,sendNow,load};
 },
 template:`
 <section class="panel accounts-panel gmv-notification-settings" aria-labelledby="gmv-notifications-title">
  <header class="accounts-panel-heading">
   <h2 id="gmv-notifications-title">飞书 GMV 通知</h2>
   <p>按北京时间发送。卡片含全部店铺的今日和本月 GMV，以及员工今日 GMV。</p>
  </header>
  <form v-if="settings" class="logistics-sync-settings" @submit.prevent="save" @input="notice=''">
   <label class="sync-enabled">
    <input v-model="settings.enabled" type="checkbox" :disabled="saving"> 启用定时通知
   </label>
   <label class="gmv-webhook">
    飞书机器人 Webhook
    <input v-model.trim="webhook" type="password" autocomplete="off" spellcheck="false" :disabled="saving"
     :required="settings.enabled&&!settings.configured"
     :placeholder="settings.configured?'已配置，留空保留当前地址':'粘贴飞书机器人 Webhook 地址'">
   </label>
   <fieldset class="gmv-notification-times" :disabled="saving">
    <legend>每日发送时间</legend>
    <div v-for="(time,index) in settings.times" :key="index" class="gmv-notification-time">
     <input v-model="settings.times[index]" type="time" step="60" required :aria-label="'发送时间 '+(index+1)">
     <button type="button" class="text-button" :disabled="settings.times.length===1" @click="settings.times.splice(index,1);notice=''"
      :aria-label="'删除发送时间 '+(index+1)">删除</button>
    </div>
    <button type="button" class="secondary gmv-notification-add" @click="addTime();notice=''">添加时间</button>
    <p v-if="invalidTimes" class="scope-note">请填写各时间，发送时间不能重复。</p>
   </fieldset>
   <div class="gmv-notification-time">
    <button type="submit" :disabled="saving||sending||invalidTimes">{{saving?'保存中…':'保存设置'}}</button>
    <button type="button" class="secondary" :disabled="!settings.configured||saving||sending" @click="sendNow">{{sending?'发送中…':'立即发送'}}</button>
   </div>
  </form>
  <p v-else-if="!error" role="status" class="scope-note">正在读取飞书通知设置…</p>
  <p v-if="error" role="alert" class="failure">{{error}} <button v-if="!settings" type="button" class="text-button" @click="load">重试</button></p>
  <p v-if="notice" role="status">{{notice}}</p>
  <p v-if="settings" class="scope-note">最近一次发送 · {{settings.last?settings.last.slot.slice(0,19)+(settings.last.slot.length>16?' · 手动':'')+' · '+(deliveryStatus[settings.last.status]||settings.last.status):'暂无发送记录'}}</p>
 </section>`
};
