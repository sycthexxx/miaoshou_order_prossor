import {ref,watch} from 'vue/dist/vue.esm-bundler.js';
import './file-dropzone.css';

export default {
 props:{title:String,hint:String,accept:String,multiple:Boolean,disabled:Boolean},
 emits:['select'],
 setup(props,{emit,expose}){
  const input=ref(null),dragging=ref(false);
  let dragDepth=0;
  function reset(){
   dragDepth=0;dragging.value=false;
   if(input.value)input.value.value='';
  }
  function select(files){
   if(props.disabled||!files?.length)return;
   emit('select',Array.from(files));
  }
  function pick(event){
   select(event.target.files);
   event.target.value='';
  }
  function enter(event){
   if(props.disabled||!event.dataTransfer?.types.includes('Files'))return;
   dragDepth++;
   dragging.value=true;
  }
  function leave(){
   dragDepth=Math.max(0,dragDepth-1);
   dragging.value=dragDepth>0;
  }
  function drop(event){
   reset();
   select(event.dataTransfer?.files);
  }
  watch(()=>props.disabled,disabled=>{if(disabled)reset()});
  expose({reset});
  return {input,dragging,pick,enter,leave,drop};
 },
 template:`<div class="file-dropzone" :class="{dragging}" @dragenter.prevent="enter" @dragover.prevent @dragleave.prevent="leave" @drop.prevent="drop">
  <input ref="input" type="file" hidden :aria-label="title" :accept="accept" :multiple="multiple" :disabled="disabled" @change="pick">
  <div class="file-dropzone-copy"><strong>{{title}}</strong><small v-if="hint">{{hint}}</small></div>
  <button type="button" class="secondary" :disabled="disabled" @click="input.click()">选择文件</button>
 </div>`
};
