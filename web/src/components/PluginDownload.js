import {ref} from 'vue/dist/vue.esm-bundler.js';
import FileDropzone from './FileDropzone.js';

const path='/workspace/procurement-plugin';

export default {
 components:{FileDropzone},
 props:{api:Function,isAdmin:Boolean},
 setup(props){
  const dialog=ref(null),entry=ref(null),file=ref(null),dropzone=ref(null);
  const loading=ref(false),uploading=ref(false),error=ref(''),notice=ref('');

  async function open(){
   error.value='';notice.value='';entry.value=null;file.value=null;
   dropzone.value?.reset();
   dialog.value.showModal();
   loading.value=true;
   try{entry.value=await props.api(path)}
   catch(e){error.value=e.message}
   finally{loading.value=false}
  }
  function close(event){
   if(uploading.value||loading.value){event?.preventDefault();return}
   dialog.value.close();
  }
  function selectFile(files){
   error.value='';notice.value='';file.value=null;
   const [next]=files;
   if(files.length!==1||!/\.zip$/i.test(next.name)||!next.size||next.size>20*1024*1024){
    error.value='请选择一个 20 MB 以内的 ZIP 文件';
    return;
   }
   file.value=next;
  }
  async function upload(){
   if(!file.value||uploading.value)return;
   const form=new FormData();
   form.append('file',file.value);
   error.value='';notice.value='';uploading.value=true;
   try{
    entry.value=await props.api(path,{method:'PUT',body:form});
    file.value=null;
    notice.value='采购插件已上传';
   }catch(e){error.value=e.message}
   finally{uploading.value=false}
  }
  const downloadUrl='/api'+path+'/download';
  return {dialog,entry,file,dropzone,loading,uploading,error,notice,open,close,selectFile,upload,downloadUrl};
 },
 template:`<div class="plugin-download">
  <button class="secondary" type="button" @click="open">插件下载</button>
  <dialog ref="dialog" class="packing-dialog plugin-download-dialog" aria-labelledby="plugin-download-title" @cancel.prevent="close">
   <header><h2 id="plugin-download-title">采购插件</h2><button type="button" class="secondary" :disabled="uploading||loading" @click="close">关闭</button></header>
   <p v-if="loading" role="status">正在读取当前版本…</p>
   <p v-else-if="entry" class="plugin-download-file"><b>{{entry.filename}}</b> <span>版本 {{entry.version}}</span> <a :href="downloadUrl" download>下载 ZIP</a></p>
   <p v-else-if="!error">管理员尚未上传采购插件</p>
   <form v-if="isAdmin" @submit.prevent="upload">
    <FileDropzone ref="dropzone" title="拖放采购插件 ZIP 到这里" hint="单个 ZIP 文件，最大 20 MB"
     accept=".zip,application/zip" :disabled="uploading||loading" @select="selectFile"/>
    <span v-if="file" role="status">已选择 {{file.name}}</span>
    <button type="submit" :disabled="uploading||loading||!file">{{uploading?'上传中…':entry?'上传并替换':'上传插件'}}</button>
   </form>
   <p v-if="notice" role="status">{{notice}}</p>
   <p v-if="error" class="error" role="alert">{{error}}</p>
  </dialog>
 </div>`
};
