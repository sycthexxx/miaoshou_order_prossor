export default {
  props:['start','end','disabled'],
  emits:['update:start','update:end'],
  template:`<fieldset class="sync-pause-fields" :disabled="disabled">
    <legend>不自动同步时段（北京时间）</legend>
    <label>开始<input type="time" :value="start || ''" :required="!!end" @input="$emit('update:start',$event.target.value)"></label>
    <label>结束<input type="time" :value="end || ''" :required="!!start" @input="$emit('update:end',$event.target.value)"></label>
    <small>可跨午夜。两项留空时全天可自动同步。</small>
  </fieldset>`
};
