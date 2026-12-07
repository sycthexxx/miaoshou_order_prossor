import {test} from 'node:test';
import assert from 'node:assert/strict';
import {chromium} from 'playwright';
import '../../extensions/procurement-helper/core.js';
import '../../extensions/procurement-helper/adapter.js';
// Minimal DOM fixture for deterministic matching tests. It does not emulate a
// real 1688 layout or claim that browser selectors have been live validated.
class Element {
 constructor(tag,text='',attrs={},children=[]){this.tagName=tag.toUpperCase();this.text=text;this.attrs=attrs;this.className=attrs.class||'';this.children=children;this.isConnected=true;this.value=attrs.value||'';for(const child of children)child.parentElement=this}
 get textContent(){return this.text+this.children.map(x=>x.textContent).join('')}
 getAttribute(name){return this.attrs[name]??null}
 getClientRects(){return this.attrs.hidden?[]:[{}]}
 getBoundingClientRect(){return this.attrs.rect||{left:600,top:350,right:700,bottom:390,width:100,height:40}}
 matches(selector){return selector.split(',').some(x=>x.startsWith('.')?this.className.split(' ').includes(x.slice(1)):['input','script','style'].includes(x)&&this.tagName===x.toUpperCase())}
 querySelectorAll(selector){const all=[];const walk=el=>{for(const child of el.children){all.push(child);walk(child)}};walk(this);if(selector==='*')return all;if(selector==='img')return all.filter(x=>x.tagName==='IMG');if(selector==='.od-gallery-list img.preview-img')return all.filter(x=>x.tagName==='IMG'&&x.className.split(' ').includes('preview-img'));if(selector.includes('input:not'))return all.filter(x=>x.tagName==='INPUT');return all.filter(x=>x.attrs['aria-selected']==='true'||/(selected|active|checked)/.test(x.className))}
 closest(selector){let el=this;while(el){if(el.matches(selector)||selector.split(',').some(s=>s==='button'?el.tagName==='BUTTON':s==='[role=spinbutton]'?el.attrs.role==='spinbutton':s==='[role=button]'?el.attrs.role==='button':false))return el;el=el.parentElement}return null}
 contains(el){return el===this||this.querySelectorAll('*').includes(el)}
 querySelector(selector){if(selector==='.item-input-number input')return this.querySelector('.item-input-number')?.querySelector('input')||null;return this.querySelectorAll('*').find(x=>selector.startsWith('#')?x.attrs.id===selector.slice(1):selector.startsWith('.')?x.matches(selector):x.tagName===selector.toUpperCase())||null}
}
globalThis.getComputedStyle=()=>({visibility:'visible'});
const makeRow=(size,n,id)=>new Element('div','',{},[new Element('span',size),new Element('span','库存897套'),new Element('input','',{value:String(n),id})]);
function fixture(){const black=new Element('button','黑色',{class:'sku-item selected'}),red=new Element('button','酒红色',{class:'sku-item'}),row=makeRow('M',1,'m'),doc=new Element('div','',{},[black,red,row]);return {black,red,row,doc,input:row.children[2]}}
const {scan}=OPProcurementDOM;
test('a spinbutton wrapper and its native input are one SKU quantity field',async t=>{
 const browser=await chromium.launch();
 t.after(()=>browser.close());
 const page=await browser.newPage();
 await page.setContent(`
  <section><span>颜色</span><button aria-pressed="true">黑色</button></section>
  <section><span>尺码</span><div class="expand-view-item">
   <span class="item-label">XL</span>
   <span role="spinbutton" aria-valuemax="5"><button>−</button><input value="0"><button>+</button></span>
  </div></section>
 `);
 for(const file of ['core.js','adapter.js'])await page.addScriptTag({path:'extensions/procurement-helper/'+file});
 const result=await page.evaluate(async()=>{
  const {pageOptions,skuOptionAt,scan,fillSkuQuantity,operatedSpec}=OPProcurementDOM;
  const spec='Negro, XL',variants=[{spec}],bindings={[spec]:{parts:['黑色','XL']}};
  const input=document.querySelector('input'),stepper=input.parentElement,plus=stepper.lastElementChild;
  const read=()=>scan(document,variants,bindings).get(spec);
  const fill=async amount=>{
   try{await fillSkuQuantity(document,variants,bindings,spec,amount);return 'ok'}catch(error){return error.message}
  };
  const options=pageOptions(document),mapped=skuOptionAt(document,document.querySelector('.item-label'));
  const initial=read(),filled=await fill(1),written=read();
  const operated=[input,plus,stepper].map(el=>operatedSpec(document,el,variants,bindings));
  const exceeds=await fill(6);
  stepper.setAttribute('aria-disabled','true');
  const disabled=await fill(2);
  stepper.removeAttribute('aria-disabled');
  const extra=input.cloneNode();
  stepper.append(extra);
  const ambiguous=[read(),await fill(3),input.value,extra.value,operatedSpec(document,plus,variants,bindings)];
  extra.remove();input.remove();
  stepper.setAttribute('aria-valuenow','4');
  const standalone=[read(),await fill(2)];
  return {options,mapped,initial,filled,written,operated,exceeds,disabled,ambiguous,standalone};
 });
 assert.deepEqual(result.options.sizes,[{label:'XL'}]);
 assert.deepEqual(result.mapped,{kind:'size',label:'XL',color:'黑色',hasColors:true});
 assert.deepEqual([result.initial,result.filled,result.written],[0,'ok',1]);
 assert.deepEqual(result.operated,['Negro, XL','Negro, XL','Negro, XL']);
 assert.match(result.exceeds,/超出/);
 assert.match(result.disabled,/无法填写/);
 assert.equal(result.ambiguous[0],null);assert.match(result.ambiguous[1],/唯一/);
 assert.deepEqual(result.ambiguous.slice(2),['1','1',null]);
 assert.equal(result.standalone[0],4);assert.match(result.standalone[1],/无法填写/);
});
test('selected color plus exact size; changed quantity and color recompute',()=>{
 const f=fixture(),variants=[{spec:'黑色,M'},{spec:'酒红色,M'},{spec:'黑色,S'}];
 assert.deepEqual([...scan(f.doc,variants)],[['黑色,M',1],['酒红色,M',null],['黑色,S',null]]);
 f.input.value='3';assert.equal(scan(f.doc,variants).get('黑色,M'),3);
 f.black.className='sku-item';f.red.className='sku-item selected';
 assert.deepEqual([...scan(f.doc,variants)],[['黑色,M',null],['酒红色,M',3],['黑色,S',null]]);
 f.input.value='';assert.equal(scan(f.doc,variants).get('酒红色,M'),null);
});
test('ambiguous inputs never green',()=>{
 const f=fixture();const other=makeRow('M',9,'duplicate');other.parentElement=f.doc;f.doc.children.push(other);const variants=[{spec:'黑色,M'}];
 assert.equal(scan(f.doc,variants).get('黑色,M'),null);
 f.black.className='';assert.equal(scan(f.doc,variants).get('黑色,M'),null);
});
test('only fills a unique mapped quantity field and respects its limits',async()=>{
 const f=fixture(),variants=[{spec:'Black,M'}],bindings={'Black,M':{alias:'黑色,M'}};
 const fill=()=>OPProcurementDOM.fillSkuQuantity(f.doc,variants,bindings,'Black,M',3);
 f.black.className='';await assert.rejects(fill,/选中映射/);
 f.black.className='selected';f.input.attrs['aria-valuemax']='2';await assert.rejects(fill,/超出/);
 assert.equal(f.input.value,'1');
 const duplicate=makeRow('M',4,'duplicate');duplicate.parentElement=f.doc;f.doc.children.push(duplicate);
 await assert.rejects(fill,/选中映射/);
 assert.equal(duplicate.children[2].value,'4');
});
test('aliases need exact match and cannot double-count one input',()=>{
 const f=fixture();const variants=[{spec:'Black,M'},{spec:'黑色,M'}];
 const result=scan(f.doc,variants,{'Black,M':{alias:'黑色,M'}});assert.equal(result.get('Black,M'),null);assert.equal(result.get('黑色,M'),null);
 assert.equal(scan(f.doc,[{spec:'Black,M'}],{'Black,M':{alias:'黑色,M'}}).get('Black,M'),1);
 f.input.attrs.hidden=true;assert.equal(scan(f.doc,[{spec:'黑色,M'}]).get('黑色,M'),null);
});

test('reads page color labels without count badges and sizes without stock/prices',()=>{
 const color=(name,count,src,hidden=false)=>new Element('button','',{hidden},[new Element('span',count),new Element('img','',{src}),new Element('span',name)]);
 const colors=new Element('section','',{},[new Element('div','颜色'),new Element('div','',{},[
 color('酒红色','2','https://images.example/red.jpg'),color('藏青色','3','https://images.example/navy.jpg'),color('隐藏色','9','https://images.example/hidden.jpg',true)
 ])]);
 // Hidden descendants in a real browser have no client rects.
 colors.children[1].children[2].children.forEach(x=>{x.attrs.hidden=true});
 const sizes=new Element('section','',{},[new Element('div','尺码'),makeRow('1XL',2,'xl'),makeRow('5XL',0,'5xl')]);
 const doc=new Element('main','',{},[colors,sizes,new Element('p','立即下单')]);
 const options=OPProcurementDOM.pageOptions(doc);
 assert.deepEqual(options.colors,[{label:'酒红色',image:'https://images.example/red.jpg'},{label:'藏青色',image:'https://images.example/navy.jpg'}]);
 assert.deepEqual(options.sizes,[{label:'1XL'},{label:'5XL'}]);
 const {skuOptionAt}=OPProcurementDOM;
 const red=colors.children[1].children[0],size=sizes.children[1];
 red.className='selected';
 assert.deepEqual(skuOptionAt(doc,red.children[1]),{kind:'color',label:'酒红色',image:'https://images.example/red.jpg',hasSizes:true});
 assert.deepEqual(skuOptionAt(doc,size.children[0]),{kind:'size',label:'1XL',color:'酒红色',hasColors:true});
 assert.equal(skuOptionAt(doc,size.children[2]),null);
 assert.equal(skuOptionAt(doc,doc.children[2]),null);
});
test('missing page options does not fabricate a mapping',()=>{
 const doc=new Element('main','',{},[new Element('span','海军蓝'),new Element('span','¥52'),new Element('span','库存999')]);
 assert.deepEqual(OPProcurementDOM.pageOptions(doc),{colors:[],sizes:[]});
});
test('clicks an annotated size and checks quantities against the complete label',()=>{
 const white=new Element('button','白色',{class:'selected'});
 const colors=new Element('section','',{},[new Element('div','颜色'),white]);
 const l=makeRow('L 【建议体重80-120斤】',0,'l');
 const text=new Element('span','XL '),note=new Element('span','【建议体重120-160斤】');
 const xlLabel=new Element('span','',{},[text,note]);
 const input=new Element('input','',{value:'1'});
 const xl=new Element('div','',{},[xlLabel,new Element('span','¥15.5'),new Element('span','库存9983件'),input]);
 const doc=new Element('main','',{},[colors,new Element('section','',{},[new Element('div','尺码'),l,xl])]);
 assert.deepEqual(OPProcurementDOM.pageOptions(doc).sizes,[{label:'L 【建议体重80-120斤】'},{label:'XL 【建议体重120-160斤】'}]);
 for(const el of [xlLabel,text,note]){
  assert.deepEqual(OPProcurementDOM.skuOptionAt(doc,el),{kind:'size',label:'XL 【建议体重120-160斤】',color:'白色',hasColors:true});
 }
 assert.equal(OPProcurementDOM.skuOptionAt(doc,input),null);
 const spec='布兰科,XL [建议体重：60-80 kg]';
 assert.equal(scan(doc,[{spec}],{[spec]:{alias:'白色,XL 【建议体重120-160斤】'}}).get(spec),1);
 assert.equal(scan(doc,[{spec}],{[spec]:{alias:'白色,XL 【建议体重80-120斤】'}}).get(spec),null);
});
test('maps a size joined to its weight or weight range without shortening the label',()=>{
 const white=new Element('button','白色',{class:'selected'});
 const joined=makeRow('XL200斤',2,'joined'),range=makeRow('XL 160-200斤',3,'range');
 for(const row of [joined,range]){row.className='expand-view-item';row.children[0].className='item-label'}
 const list=new Element('div','',{class:'expand-view-list'},[joined,range]);
 const doc=new Element('main','',{},[new Element('section','',{},[new Element('div','颜色'),white]),list]);
 assert.deepEqual(OPProcurementDOM.pageOptions(doc).sizes,[{label:'XL200斤'},{label:'XL 160-200斤'}]);
 assert.deepEqual(OPProcurementDOM.skuOptionAt(doc,joined.children[0]),{kind:'size',label:'XL200斤',color:'白色',hasColors:true});
 assert.deepEqual([...scan(doc,[{spec:'白色,XL200斤'},{spec:'白色,XL 160-200斤'}])],[['白色,XL200斤',2],['白色,XL 160-200斤',3]]);
});
test('uses the expand-view item label without guessing its format or treating tracking data as identifiers',()=>{
 const white=new Element('button','白色',{class:'selected'});
 const label=new Element('span','加厚款/两件装',{class:'item-label','data-spm-anchor-id':'a261y.skuSelection.i1'});
 const input=new Element('input','',{value:'2',role:'spinbutton'});
 let control=input;
 for(let i=0;i<7;i++)control=new Element('div','',{},[control]);
 const row=new Element('div','',{class:'expand-view-item v-flex'},[new Element('div','',{},[label]),new Element('span','库存9955件'),control]);
 const doc=new Element('main','',{},[new Element('section','',{},[new Element('div','颜色'),white]),new Element('div','',{class:'expand-view-list'},[row])]);
 assert.deepEqual(OPProcurementDOM.pageOptions(doc).sizes,[{label:'加厚款/两件装'}]);
 assert.deepEqual(OPProcurementDOM.skuOptionAt(doc,label),{kind:'size',label:'加厚款/两件装',color:'白色',hasColors:true});
 assert.equal(OPProcurementDOM.skuOptionAt(doc,input),null);
 const bindings={'原规格':{alias:'白色,加厚款/两件装',parts:['白色','加厚款/两件装']}};
 assert.equal(scan(doc,[{spec:'原规格'}],bindings).get('原规格'),2);
});
test('a color with its own quantity row maps and fills as a single specification',async()=>{
 const photo=new Element('img','',{src:'https://images.example/red-green.jpg'});
 const label=new Element('span','红绿',{class:'item-label'});
 const input=new Element('input','',{value:'1'});
 const row=new Element('div','',{class:'expand-view-item'},[
  new Element('div','',{},[photo,label]),new Element('span','¥4.99'),new Element('span','库存2012顶'),input
 ]);
 const list=new Element('div','',{class:'expand-view-list'},[row]);
 const doc=new Element('main','',{},[new Element('div','颜色'),list]);
 assert.deepEqual(OPProcurementDOM.pageOptions(doc),{colors:[],sizes:[{label:'红绿'}]});
 for(const target of [label,photo]){
  assert.deepEqual(OPProcurementDOM.skuOptionAt(doc,target),{kind:'size',label:'红绿',color:'',hasColors:false});
 }
 assert.equal(OPProcurementDOM.skuOptionAt(doc,input),null);
 for(const parts of [['红绿'],['红绿','红绿']]){
  const variants=[{spec:'红色和绿色'}],bindings={'红色和绿色':{parts}};
  await OPProcurementDOM.fillSkuQuantity(doc,variants,bindings,'红色和绿色',1);
  assert.equal(scan(doc,variants,bindings).get('红色和绿色'),1);
 }
});
test('reads the supplied SKU row even without an expand-view-list wrapper',async()=>{
 const photo=new Element('img','',{src:'https://cbu01.alicdn.com/img/ibank/sku.jpg_sum.jpg'});
 const imageBox=new Element('div','',{class:'ant-image v-image-wrap item-image-icon'},[photo]);
 const label=new Element('span','红绿',{class:'item-label'});
 const input=new Element('input','',{role:'spinbutton',value:'1'});
 const counter=new Element('span','',{class:'item-input-number'},[new Element('div','',{},[input])]);
 const row=new Element('div','',{class:'expand-view-item v-flex'},[
  new Element('div','',{class:'v-flex'},[imageBox,label]),
  new Element('span','¥4.99'),new Element('span','库存2012顶'),counter
 ]);
 const skuSection=new Element('section','',{},[new Element('h3','颜色'),new Element('div','',{},[row]),new Element('div','其它说明')]);
 const related=new Element('section','',{},[new Element('h3','颜色'),new Element('button','其它商品颜色')]);
 const doc=new Element('main','',{},[skuSection,related]);
 assert.deepEqual(OPProcurementDOM.pageOptions(doc),{colors:[],sizes:[{label:'红绿'}]});
 for(const target of [label,photo,imageBox]){
  assert.deepEqual(OPProcurementDOM.skuOptionAt(doc,target),{kind:'size',label:'红绿',color:'',hasColors:false});
 }
 assert.equal(OPProcurementDOM.skuOptionAt(doc,input),null);
 assert.equal(OPProcurementDOM.skuOptionAt(doc,counter),null);
 assert.equal(scan(doc,[{spec:'红绿'}]).get('红绿'),1);
});
test('recognizes a single SKU row with different wrappers and no size heading',async()=>{
 const rect=(left,right,top=220,bottom=248)=>({left,right,top,bottom});
 const photo=new Element('img','',{src:'https://images.example/red-green.jpg',rect:rect(0,32)});
 const label=new Element('span','红绿',{rect:rect(40,80)});
 const input=new Element('input','',{role:'spinbutton',value:'2',rect:rect(300,332)});
 const row=new Element('div','',{},[
  new Element('div','',{rect:rect(0,80)},[photo,label]),
  new Element('span','¥4.99',{rect:rect(160,200)}),new Element('span','库存2012顶',{rect:rect(210,280)}),input
 ]);
 for(const head of ['', '颜色']){
  const doc=new Element('main','',{},[new Element('h3',head,{rect:rect(0,80,170,200)}),row]);
  assert.deepEqual(OPProcurementDOM.pageOptions(doc),{colors:[],sizes:[{label:'红绿'}]});
  for(const target of [label,photo]){
   assert.deepEqual(OPProcurementDOM.skuOptionAt(doc,target),{kind:'size',label:'红绿',color:'',hasColors:false});
  }
  const variants=[{spec:'红色和绿色'}],bindings={'红色和绿色':{parts:['红绿']}};
  await OPProcurementDOM.fillSkuQuantity(doc,variants,bindings,'红色和绿色',2);
 }
});
test('1688 SKU photos prefer the original URL and retain the thumbnail as a fallback',()=>{
 const original='https://cbu01.alicdn.com/img/sku.jpg';
 const {skuImageSources}=OPProcurementDOM;
 for(const suffix of ['_50x50.jpg','_100x100q90.jpg_.webp','?x-oss-process=image%2Fresize%2Cw_60']){
  assert.deepEqual(skuImageSources(original+suffix),[original,original+suffix]);
 }
 assert.deepEqual(skuImageSources(original),[original]);
 const external='https://images.example/img/sku.jpg_50x50.jpg';
 assert.deepEqual(skuImageSources(external),[external]);
});
test('reads the displayed gallery photo and verifies its SKU when the image IDs match',()=>{
 const base='https://cbu01.alicdn.com/';
 const color=(label,file,attrs)=>new Element('button','',attrs,[new Element('img','',{src:base+file+'_40x40.jpg'}),new Element('span',label)]);
 const red=color('红色','red.jpg',{class:'selected'}),black=color('黑色','black.jpg',{});
 const gallery=new Element('img','',{rect:{left:15,top:80,right:515,bottom:580,width:500,height:500}});
 Object.assign(gallery,{src:base+'red.jpg',naturalWidth:650,naturalHeight:650});
 const unrelated=new Element('img','',{rect:{left:900,top:80,right:1500,bottom:680,width:600,height:600}});
 Object.assign(unrelated,{src:base+'other.jpg',naturalWidth:650,naturalHeight:650});
 const colors=new Element('section','',{},[new Element('span','颜色'),red,black]);
 const doc=new Element('main','',{},[gallery,unrelated,colors]);
 const reading=()=>OPProcurementDOM.pageOptions(doc,true).gallery;
 assert.deepEqual(reading(),{image:gallery.src,color:'红色',confirmed:true});
 red.className='';black.className='selected';
 assert.deepEqual(reading(),{image:gallery.src,color:'黑色',confirmed:false,otherColor:true});
 gallery.src=base+'another-black-image.jpg';
 assert.deepEqual(reading(),{image:gallery.src,color:'黑色',confirmed:false,otherColor:false});
});
test('prefers the visible 1688 preview slide and matches its WebP URL to the SKU thumbnail',()=>{
 const original='https://cbu01.alicdn.com/img/ibank/O1CN01toej6qrpg9C3thOC_!!2208504019122-0-cib.jpg';
 const photo=(src,left)=>Object.assign(new Element('img','',{class:'ant-image-img preview-img',rect:{left,top:20,right:left+190,bottom:220,width:190,height:200}}),{src,naturalWidth:650,naturalHeight:700});
 const current=photo(original+'_.webp',0),offscreen=photo('https://cbu01.alicdn.com/other.jpg',190);
 const list=new Element('ul','',{class:'od-gallery-list no-scrollbar'},[new Element('li','',{},[offscreen]),new Element('li','',{},[current])]);
 const wrapper=new Element('div','',{class:'od-gallery-list-wapper',rect:current.getBoundingClientRect()},[list]);
 const preview=new Element('div','',{class:'od-gallery-preview'},[wrapper]);
 const coffee=new Element('button','',{},[new Element('img','',{src:original+'_40x40.jpg'}),new Element('span','浅咖')]);
 const colors=new Element('section','',{},[new Element('span','颜色'),coffee]);
 const doc=new Element('main','',{},[preview,colors]);
 assert.deepEqual(OPProcurementDOM.pageOptions(doc,true).gallery,{image:current.src,color:'浅咖',confirmed:true});
});

test('quantity input and plus/minus follow only the uniquely matched SKU',()=>{
 const f=fixture(),plus=new Element('button','+'),minus=new Element('button','−');
 plus.parentElement=f.row;minus.parentElement=f.row;f.row.children.push(plus,minus);
 const variants=[{spec:'黑色,M'},{spec:'酒红色,M'}];
 const {operatedSpec}=OPProcurementDOM;
 for(const control of [f.input,plus,minus])assert.equal(operatedSpec(f.doc,control,variants),'黑色,M');
 assert.equal(operatedSpec(f.doc,f.red,variants),null);
 f.black.className='';f.red.className='selected';assert.equal(operatedSpec(f.doc,plus,variants),'酒红色,M');
 assert.equal(operatedSpec(f.doc,plus,[{spec:'Red,M'}],{'Red,M':{alias:'酒红色,M'}}),'Red,M');
 const duplicate=makeRow('M',1,'duplicate');duplicate.parentElement=f.doc;f.doc.children.push(duplicate);
 assert.equal(operatedSpec(f.doc,plus,variants),null);
});

test('icon-only quantity button follows its input without plus/minus text',()=>{
 const f=fixture(),icon=new Element('svg'),button=new Element('button','',{},[icon]);
 button.parentElement=f.row;f.row.children.push(button);
 assert.equal(OPProcurementDOM.operatedSpec(f.doc,icon,[{spec:'黑色,M'}]),'黑色,M');
});

test('operation identity does not depend on quantity validity, change or demand equality',()=>{
 const f=fixture(),plus=new Element('button','+');plus.parentElement=f.row;f.row.children.push(plus);
 const variants=[{spec:'黑色,M',quantity:5}];
 for(const n of ['0','1','5','9','','-','1.']){
  f.input.value=n;
  assert.equal(OPProcurementDOM.operatedSpec(f.doc,plus,variants),'黑色,M');
  assert.equal(OPProcurementDOM.operatedSpec(f.doc,f.input,variants),'黑色,M');
 }
 assert.equal(OPProcurementDOM.scan(f.doc,variants).get('黑色,M'),null,'incomplete numeric input still cannot turn green');
});

test('quantity checks and operation follow use the same shared-color effective aliases',async()=>{
 await import('../../extensions/procurement-helper/mappings.js');
 const f=fixture(),state=OPMappings.empty(),variants=[{spec:'深黑,M',quantity:1}];
 OPMappings.apply(state,'深黑,L','黑色,L');
 const bindings=OPMappings.effective(state,variants);
 assert.equal(OPProcurementDOM.scan(f.doc,variants,bindings).get('深黑,M'),1);
 assert.equal(OPProcurementDOM.operatedSpec(f.doc,f.input,variants,bindings),'深黑,M');
 const ledger=new Map();const checked=OPProcurement.reconcile(variants,new Map([['深黑,M',1]]),ledger,new Set(['黑色']),bindings);
 assert.equal(checked.get('深黑,M').quantity,1);
 OPMappings.apply(state,'深黑,L','酒红色,L');
 const changed=OPMappings.effective(state,variants),readings=OPProcurementDOM.scan(f.doc,variants,changed);
 assert.equal(readings.get('深黑,M'),null);assert.equal(OPProcurementDOM.operatedSpec(f.doc,f.input,variants,changed),null);
 assert.equal(OPProcurement.reconcile(variants,readings,ledger,new Set(['黑色']),changed).get('深黑,M').quantity,null);
});
