import {onMounted,onUnmounted,ref} from 'vue/dist/vue.esm-bundler.js';

export default {
 props:['api','account'],
 setup(props){
  const occupied=ref(null),occupiedBy=ref(''),opening=ref(false),error=ref('');
  const accountPath='/accounts/'+encodeURIComponent(props.account)+'/desktop-session';
  let socket,timer,disposed=false,attempt=0,controller,popup;

  function connect(){
   if(disposed)return;
   const url=new URL('/api'+accountPath+'/ws',location.origin);
   url.protocol=url.protocol==='https:'?'wss:':'ws:';
   socket=new WebSocket(url);
   socket.onmessage=({data})=>{
    let message;
    try{message=JSON.parse(data)}catch{return}
    if(typeof message.occupied!=='boolean')return;
    occupied.value=message.occupied;
    occupiedBy.value=message.occupied&&typeof message.user==='string'?message.user:'';
    attempt=0;
   };
   socket.onclose=()=>{
    if(disposed)return;
    occupied.value=null;
    occupiedBy.value='';
    timer=setTimeout(connect,Math.min(15000,1000*2**Math.min(attempt++,4)));
   };
  }

  async function open(){
   if(opening.value||occupied.value)return;
   error.value='';
   const tab=window.open('about:blank','_blank');
   if(!tab){
    error.value='浏览器拦截了新标签页，请允许弹出窗口后重试。';
    return;
   }
   popup=tab;
   tab.opener=null;
   tab.document.title='正在打开远程浏览器';
   tab.document.body.textContent='正在打开远程浏览器…';
   controller=new AbortController();
   const signal=controller.signal;
   const checkClosed=setInterval(()=>{if(tab.closed)controller.abort()},500);
   opening.value=true;
   try{
    const result=await props.api(accountPath,{method:'POST',signal});
    if(!tab.closed)tab.location.replace(result.desktopURL);
   }catch(e){
    tab.close();
    if(!disposed&&!signal.aborted)error.value=e.message;
   }finally{
    clearInterval(checkClosed);
    controller=null;
    popup=null;
    opening.value=false;
   }
  }
  onMounted(connect);
  onUnmounted(()=>{
   disposed=true;
   clearTimeout(timer);
   socket?.close();
   controller?.abort();
   popup?.close();
  });
  return{occupied,occupiedBy,opening,error,open};
 },
 template:`<div class="remote-browser-controls">
  <button class="secondary" type="button" :disabled="opening||occupied===true" @click="open">{{opening?'正在打开…':'打开远程浏览器'}}</button>
  <small v-if="!opening&&occupied===true" role="status"><strong v-if="occupiedBy">{{occupiedBy}} </strong>正在使用此妙手账号的远程浏览器，关闭后可打开。</small>
  <small v-else-if="occupied===null" role="status">正在连接远程浏览器状态…</small>
  <small v-if="error" class="failure" role="alert">{{error}}</small>
 </div>`
};
