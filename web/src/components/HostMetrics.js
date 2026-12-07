import {onMounted,onUnmounted,ref} from 'vue/dist/vue.esm-bundler.js';
import {openJSONStream} from '../lib/json-stream.js';

const number=new Intl.NumberFormat('zh-CN',{maximumFractionDigits:1});

export default {
 setup(){
  const snapshot=ref(null),status=ref('正在连接');
  let stop;
  onMounted(()=>{
   stop=openJSONStream('/api/workspace/host-metrics/ws',{
    onDisconnect(){
     snapshot.value=null;
     status.value='正在重连';
    },
    onMessage(data){
     if(!Number.isFinite(data?.memoryPercent)||!Number.isFinite(data.memoryTotal)||data.memoryTotal<=0){
      snapshot.value=null;
      status.value='暂不可用';
     }else{
      snapshot.value=data;
     }
     return true;
    }
   });
  });
  onUnmounted(()=>stop?.());
  return {
   snapshot,status,
   usage:value=>Number.isFinite(value)?number.format(value)+'%':'—',
   total:bytes=>number.format(bytes/(1024**3))+' GiB'
  };
 },
 template:`<div class="host-metrics" role="group" aria-label="宿主机资源">
  <template v-if="snapshot">
   <span>CPU <b>{{usage(snapshot.cpuPercent)}}</b></span>
   <span>内存 <b>{{usage(snapshot.memoryPercent)}}</b><span class="host-memory-total" aria-label="总内存"> / {{total(snapshot.memoryTotal)}}</span></span>
  </template>
  <span v-else>宿主机资源 · {{status}}</span>
 </div>`
};
