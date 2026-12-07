export function openJSONStream(path,{onMessage,onConnecting,onDisconnect,origin=location.origin,Socket=WebSocket,schedule=setTimeout,cancel=clearTimeout}){
 const url=new URL(path,origin);
 url.protocol=url.protocol==='https:'?'wss:':'ws:';
 let disposed=false,socket,timer,attempt=0;
 function retry(){
  if(disposed||timer!=null)return;
  onDisconnect?.();
  timer=schedule(()=>{timer=null;connect()},Math.min(15000,1000*2**Math.min(attempt++,4)));
 }
 function connect(){
  if(disposed)return;
  onConnecting?.();
  let current;
  try{current=new Socket(url.href);socket=current}catch{retry();return}
  current.onmessage=event=>{
   if(disposed||socket!==current)return;
   let message;
   try{message=JSON.parse(event.data)}catch{return}
   if(onMessage(message))attempt=0;
  };
  current.onerror=()=>{if(!disposed&&socket===current)current.close()};
  current.onclose=()=>{if(!disposed&&socket===current)retry()};
 }
 connect();
 return ()=>{
  disposed=true;
  if(timer!=null)cancel(timer);
  if(socket){
   socket.onmessage=null;socket.onerror=null;socket.onclose=null;socket.close();
  }
 };
}
