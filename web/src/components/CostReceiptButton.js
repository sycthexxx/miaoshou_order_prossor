export default {
 props:{cost:Object,kind:{type:String,default:'shop'}},
 emits:['preview'],
 setup(props){
  const receiptURL=()=>'/api/workspace/costs/'+props.cost.id+'/receipt?'+new URLSearchParams({file:props.cost.receipts[0].id,kind:props.kind});
  return {receiptURL};
 },
 template:`<button v-if="cost.hasReceipt" type="button" class="cost-receipt-trigger" aria-label="查看凭据" @click="$emit('preview',cost)">
  <img v-if="cost.receiptType?.startsWith('image/')" :src="receiptURL()" alt="凭据缩略图" loading="lazy" decoding="async">
  <span v-else class="cost-pdf-label">PDF</span>
  <span v-if="cost.receipts.length>1" class="cost-receipt-count">+{{cost.receipts.length-1}}</span>
 </button><span v-else>—</span>`
};
