(()=>{
 const {normalize,tokens,quantity}=OPProcurement;
 const inputSelector='input:not([type=hidden]):not([type=checkbox]):not([type=radio]):not([type=submit]):not([type=button]),[role=spinbutton]';
 const sizeRowSelector='.expand-view-item';
 const sizeLabel=/^(?:\d{0,2}X{0,5}[SML]|均码|大码|小码|加大码|\d{2,3}(?:码|cm)?)(?:\s*(?:【[^】]+】|\[[^\]]+\]|（[^）]+）|\([^)]+\)))*$/i;
 function visible(el){return !!el&&el.isConnected&&el.getClientRects().length>0&&getComputedStyle(el).visibility!=='hidden'}
 function quantityFields(root){
  // A spinbutton wrapping a visible input represents the same quantity control.
  return [...root.querySelectorAll(inputSelector)].filter(el=>
   visible(el)&&(el.matches('input')||![...el.querySelectorAll(inputSelector)].some(visible))
  );
 }
 function value(el){return quantity(el.matches('input')?el.value:el.getAttribute('aria-valuenow')??el.textContent)}
 function labels(el){return new Set([...el.querySelectorAll('*')].filter(x=>!x.children.length&&!x.matches('input,script,style')&&visible(x)).map(x=>normalize(x.textContent)).filter(x=>x&&x.length<100))}
 function besideInput(label,input){
  const a=label.getBoundingClientRect(),b=input.getBoundingClientRect();
  return a.right<=b.left&&Math.min(a.bottom,b.bottom)>Math.max(a.top,b.top);
 }
 function sizeControl(row,input){
  const label=row.querySelector('.item-label');
  if(visible(label)&&label.textContent.trim()&&(row.matches(sizeRowSelector)||besideInput(label,input)))return label;
  if(row.matches(sizeRowSelector))return null;
  return [...row.querySelectorAll('*')].find(el=>{
   const text=el.textContent.trim();
   return text.length<100&&sizeLabel.test(text)&&visible(el)&&!el.matches('input,script,style')&&!el.querySelectorAll(inputSelector).length;
  });
 }
 function selected(el){return el.getAttribute('aria-selected')==='true'||el.getAttribute('aria-pressed')==='true'||el.getAttribute('data-state')==='checked'||/(^|[\s_-])(selected|active|checked)([\s_-]|$)/i.test(el.className||'')}
 function activeLabels(doc){const out=new Set();for(const el of doc.querySelectorAll('[aria-selected=true],[aria-pressed=true],[data-state=checked],[class*=selected],[class*=active],[class*=checked]')){if(!visible(el)||!selected(el))continue;for(const x of labels(el))out.add(x);const text=normalize(el.textContent);if(text.length<100)out.add(text)}return out}
 function rowFor(input,wanted){let el=input.closest(sizeRowSelector)||input.parentElement;for(let i=0;el&&i<6;i++,el=el.parentElement){const fields=quantityFields(el);if(fields.length>1)return null;const names=labels(el);
  if(!wanted.every(t=>names.has(t))){
   const size=sizeControl(el,input);if(size)names.add(normalize(size.textContent));
  }
  if(wanted.some(t=>names.has(t)))return {el,names};
  if(el.matches(sizeRowSelector))return null;
 }return null}
 function inspect(input,spec,active,identityOnly=false){const wanted=tokens(spec);if(!wanted.length||!visible(input))return null;const row=rowFor(input,wanted);if(!row)return null;
 // Every specification component must be present as an exact row label or
 // an explicitly selected option. A substring/fuzzy match never turns green.
 if(!wanted.every(t=>row.names.has(t)||active.has(t)))return null;
 const n=value(input);return n===null&&!identityOnly?null:{input,quantity:n};
 }
 function scanMatches(doc,variants,bindings={},identityOnly=false){
 const active=activeLabels(doc),inputs=quantityFields(doc),results=new Map(),owners=new Map();
 for(const v of variants){const binding=bindings[v.spec],spec=binding?.parts||binding?.alias||v.spec;const candidates=inputs.map(el=>inspect(el,spec,active,identityOnly)).filter(Boolean);
  if(candidates.length===1){const hit=candidates[0];results.set(v.spec,hit);const prior=owners.get(hit.input)||[];prior.push(v.spec);owners.set(hit.input,prior)}
 }
 // One 1688 row cannot satisfy two different demand specifications.
 for(const specs of owners.values())if(specs.length>1)for(const spec of specs)results.delete(spec);
 return results;
 }
 function scan(doc,variants,bindings={}){const results=scanMatches(doc,variants,bindings);return new Map(variants.map(v=>[v.spec,results.get(v.spec)?.quantity??null]))}
 async function fillSkuQuantity(doc,variants,bindings,spec,amount,isCurrent=()=>true){
  if(!Number.isSafeInteger(amount)||amount<=0)throw Error('采购需求数量无效，无法填写。');
  if(!isCurrent())throw Error('商品或规格映射已变化，请重新点击填入。');
  const binding=bindings[spec],color=tokens(binding?.parts||binding?.alias||spec)[0];
  let hit=scanMatches(doc,variants,bindings,true).get(spec);
  if(!hit&&!activeLabels(doc).has(color)){
   const option=readOptions(doc).colors.find(item=>normalize(item.label)===color);
   if(option)await selectSkuColor(doc,option,()=>scanMatches(doc,variants,bindings,true).get(spec),isCurrent);
   hit=scanMatches(doc,variants,bindings,true).get(spec);
  }
  if(!isCurrent())throw Error('商品或规格映射已变化，请重新点击填入。');
  const input=hit?.input;
  if(!input){
   if(activeLabels(doc).has(color))throw Error('已选中映射颜色，但未能确认唯一的尺码数量框。');
   throw Error('请先在 1688 选中映射的颜色或规格，确保数量框可见。');
  }
  const controls=[input,input.parentElement?.closest('[role=spinbutton]')].filter(Boolean);
  if(!input.matches('input')||input.disabled||input.readOnly||controls.some(el=>el.getAttribute('aria-disabled')==='true'||el.getAttribute('aria-readonly')==='true')){
   throw Error('该规格的数量框无法填写，请在 1688 手动选择。');
  }
  if(hit.quantity===amount)return;
  for(const el of controls){
   const min=quantity(el.getAttribute('min')||el.getAttribute('aria-valuemin'));
   const max=quantity(el.getAttribute('max')||el.getAttribute('aria-valuemax'));
   if((min!==null&&amount<min)||(max!==null&&amount>max))throw Error('需求数量超出 1688 允许的范围。');
  }
  const view=input.ownerDocument.defaultView;
  const setValue=Object.getOwnPropertyDescriptor(view.HTMLInputElement.prototype,'value').set;
  input.focus({preventScroll:true});
  // Use the native setter so controlled inputs can detect the change.
  setValue.call(input,String(amount));
  input.dispatchEvent(new view.Event('input',{bubbles:true}));
  input.dispatchEvent(new view.Event('change',{bubbles:true}));
  input.blur();
 }
 async function selectSkuColor(doc,option,findQuantity,isCurrent){
  const {control,label,ambiguous}=option,color=normalize(label);
  if(!isCurrent()||ambiguous||control.closest('[disabled],[aria-disabled="true"]')){
   throw Error('无法唯一选中映射的颜色，请核对 1688 规格。');
  }
  control.click();
  const until=Date.now()+3500;
  let seenColor=false,settledAt=0,lastInput,lastQuantity;
  while(isCurrent()&&Date.now()<until){
   const active=activeLabels(doc).has(color);
   if(seenColor&&!active)break;
   if(active){
    seenColor=true;
    const hit=findQuantity();
    // The color highlight can change before the quantity rows finish rendering.
    if(hit&&hit.input===lastInput&&hit.quantity===lastQuantity){
     if(Date.now()>=settledAt)return;
    }else{
     lastInput=hit?.input;lastQuantity=hit?.quantity;settledAt=Date.now()+400;
    }
   }
   await new Promise(resolve=>setTimeout(resolve,80));
  }
  if(seenColor)throw Error('已选中映射颜色，但未能确认唯一的尺码数量框。');
  throw Error('未能确认 1688 已选中映射的颜色，数量未填写。');
 }
 function quantityControl(target){
  if(!target)return null;
  const direct=target.closest?.('input,[role=spinbutton]');
  if(direct){
   if(direct.matches('input'))return direct;
   const fields=quantityFields(direct);
   return fields.length>1?null:fields[0]||direct;
  }
  // A color button is not a quantity action. Only +/- controls are considered.
  const button=target.closest?.('button,[role=button]')||target.closest?.('svg')?.parentElement||target;
  const text=String(button.textContent||'').trim(),aria=button.getAttribute?.('aria-label')||'';
  const iconButton=!text&&(button.tagName==='BUTTON'||button.getAttribute?.('role')==='button'||button.querySelector?.('svg'));
  if(!iconButton&&!/^[+＋−–—－-]$/.test(text)&&!/^(增加|减少|加|减|increment|decrement)(数量)?$/i.test(aria))return null;
  let parent=button.parentElement;
  for(let i=0;parent&&i<5;i++,parent=parent.parentElement){const fields=quantityFields(parent);if(fields.length>1)return null;if(fields.length===1)return fields[0]}
  return null;
 }
 function operatedSpec(doc,target,variants,bindings={}){
  const input=quantityControl(target);if(!input)return null;
  const matches=scanMatches(doc,variants,bindings,true);
  for(const [spec,hit] of matches)if(hit.input===input)return spec;
  return null;
 }
 function optionText(text){
  const s=String(text||'').trim();
  if(!s||s.length>60||/^[\d\s.+−-]+$/.test(s)||/[¥￥]|库存|已选|合计|立即下单|采购车/.test(s))return '';
  return s;
 }
 function optionImage(img){
  const src=img?.currentSrc||img?.getAttribute('src')||'';
  return /^(?:https?:)?\/\//i.test(src)?(src.startsWith('//')?'https:'+src:src):'';
 }
 // Read visible labels, not page globals or network responses. A heading bounds
 // each group; quantity badges are never part of the color name.
 function readOptions(doc){
  const all=[...doc.querySelectorAll('*')].filter(visible),headings=new Set(['颜色','颜色分类','尺码','尺寸','规格']);
  const colors=new Map(),sizes=new Map(),singleLayerRows=new Set();
  for(const heading of all){
   if(heading.children.length||!['颜色','颜色分类'].includes(String(heading.textContent).trim()))continue;
   let container=heading.parentElement;
   for(let depth=0;container&&depth<4;depth++,container=container.parentElement){
    const nodes=[...container.querySelectorAll('*')];let started=false;const found=[];
    let firstQuantityRow;
    for(const el of nodes){
     if(el===heading){started=true;continue}
     if(!started||!visible(el))continue;
     if(el.matches(sizeRowSelector)&&el.querySelector('.item-label')&&el.querySelector('.item-input-number input')){
      firstQuantityRow=el;break;
     }
     if(el.children.length)continue;
     const text=String(el.textContent).trim();if(headings.has(text))break;
     const label=optionText(text);if(label)found.push({label,el});
    }
    if(!found.length){
     if(!firstQuantityRow)continue;
     // "颜色" followed straight by quantity rows is a single-layer SKU list.
     const list=firstQuantityRow.parentElement;
     for(const row of list.children)if(row.matches(sizeRowSelector))singleLayerRows.add(row);
     break;
    }
    for(const {label,el} of found){let image='',control=el,parent=el;for(let i=0;parent&&parent!==container&&i<4;i++,parent=parent.parentElement){
      const peers=found.filter(x=>parent===x.el||parent.contains?.(x.el));if(peers.length>1)break;
      if(parent.matches('button,[role=button],a,[tabindex]'))control=parent;
      image=optionImage(parent.querySelector('img'));if(image){control=parent;break}
     }
     const key=normalize(label),prior=colors.get(key);
     colors.set(key,{label,image,control,ambiguous:!!(prior&&(prior.ambiguous||prior.control!==control))});
    }
    break;
   }
  }
  const rowColors=new Set();
  for(const input of quantityFields(doc)){
   let parent=input.closest(sizeRowSelector)||input.parentElement;
   for(let depth=0;parent&&depth<6;depth++,parent=parent.parentElement){
    if(quantityFields(parent).length>1)break;
    let control=sizeControl(parent,input);
    const spinbutton=input.closest('[role=spinbutton]')||input.getAttribute('type')==='number';
    if(!control&&spinbutton){
     // Some single-layer layouts put the option and its quantity in the same row
     // without the expand-view classes or a conventional size label.
     const inline=[...colors.values()].filter(({control:option,ambiguous})=>!ambiguous&&parent.contains(option)&&besideInput(option,input));
     if(inline.length===1)control=inline[0].control;
     else if(!inline.length){
      const labels=[...parent.querySelectorAll('*')].filter(el=>!el.children.length&&visible(el)&&besideInput(el,input)&&
       !headings.has(el.textContent.trim())&&optionText(el.textContent));
      if(labels.length===1)control=labels[0];
     }
    }
    if(control){
     const label=control.textContent.trim(),key=normalize(label),color=colors.get(key);
     const inRow=color&&parent.contains(color.control);
     if(inRow)rowColors.add(key);
     const adjacentImages=[...parent.querySelectorAll('img')].filter(img=>visible(img)&&besideInput(img,input));
     const imageBox=parent.matches(sizeRowSelector)?parent.querySelector('.item-image-icon'):null;
     const image=imageBox?.querySelector('img')||(inRow?parent.querySelector('img'):adjacentImages.length===1?adjacentImages[0]:null);
     sizes.set(key,{label,control,image:optionImage(image),imageControl:imageBox||image,singleLayer:singleLayerRows.has(parent)});
     break;
    }
   }
  }
  // A color label in a row with its own quantity is a complete SKU, not a switch.
  for(const key of rowColors)colors.delete(key);
  if(sizes.size&&[...sizes.values()].every(option=>option.singleLayer))colors.clear();
  return {colors:[...colors.values()],sizes:[...sizes.values()]};
 }
 function pageOptions(doc,includeGallery=false){
  const {colors,sizes}=readOptions(doc);
  const options={colors:colors.map(({label,image})=>({label,image})),sizes:sizes.map(({label})=>({label}))};
  if(includeGallery){
   const rowImages=sizes.filter(({image})=>image);
   options.gallery=colorGallery(doc,[...colors,...rowImages]);
   options.rowImages=rowImages.map(({label,image})=>({label,image}));
  }
  return options;
 }
 function skuImageSources(image){
  if(!image)return [];
  let url;try{url=new URL(image)}catch{return [image]}
  if(!/(^|\.)alicdn\.com$/i.test(url.hostname))return [image];
  const before=url.href;
  // Strip only known thumbnail transforms on the same SKU image.
  url.pathname=url.pathname.replace(/(\.(?:jpe?g|png|webp))_(?:sum|\d{1,4}x\d{1,4}[a-z]*(?:q\d+)?)\.(?:jpe?g|png|webp)(?:_\.(?:webp|avif))?$/i,'$1');
  if(/^image\/resize(?:,|\/|$)/i.test(url.searchParams.get('x-oss-process')||''))url.searchParams.delete('x-oss-process');
  return url.href===before?[image]:[url.href,image];
 }
 function skuImageKey(image){
  return skuImageSources(image)[0]?.replace(/(\.(?:jpe?g|png))_\.(?:webp|avif)(?=[?#]|$)/i,'$1');
 }
 function colorGallery(doc,colors){
  if(!colors.length)return null;
  const preview=doc.querySelector('.od-gallery-preview');
  const frame=preview&&(preview.querySelector('.od-gallery-list-wapper')||preview).getBoundingClientRect();
  const controls=preview?[]:colors.map(({control})=>control.getBoundingClientRect());
  const left=Math.min(...controls.map(r=>r.left)),top=Math.min(...controls.map(r=>r.top));
  const active=activeLabels(doc),selected=colors.filter(({label})=>active.has(normalize(label)));
  const color=selected.length===1?normalize(selected[0].label):'';
  const imageKeys=new Map();
  for(const option of colors){
   const key=skuImageKey(option.image);
   if(key)imageKeys.set(key,imageKeys.has(key)?'':normalize(option.label));
  }
  let largest=0,image='';
  // Offscreen slides can still have layout boxes. Use the part inside the gallery viewport.
  for(const img of preview?preview.querySelectorAll('.od-gallery-list img.preview-img'):doc.querySelectorAll('img')){
   if(!visible(img)||!img.naturalWidth)continue;
   const rect=img.getBoundingClientRect();
   const src=img.currentSrc||img.src;
   if(!/^https?:\/\//i.test(src))continue;
   let area=rect.width*rect.height;
   if(frame){
    area=Math.max(0,Math.min(rect.right,frame.right)-Math.max(rect.left,frame.left))*
      Math.max(0,Math.min(rect.bottom,frame.bottom)-Math.max(rect.top,frame.top));
   }else if(Math.min(img.naturalWidth,img.naturalHeight)<240||rect.width<220||rect.height<220||
      rect.right>left+20||rect.top>=top||rect.bottom<top)continue;
   else if(color&&imageKeys.get(skuImageKey(src))===color)return {image:src,color,confirmed:true};
   if(area>largest){largest=area;image=src}
  }
  if(!image)return null;
  const owner=imageKeys.get(skuImageKey(image));
  if(owner&&(preview||owner===color))return {image,color:owner,confirmed:true};
  return {image,color,confirmed:false,otherColor:!!owner};
 }
 function skuOptionAt(doc,target){
  if(!target||target.closest?.('input,[role=spinbutton],.item-input-number'))return null;
  const {colors,sizes}=readOptions(doc);
  const size=sizes.find(({control,imageControl})=>control.contains(target)||imageControl?.contains(target));
  if(size){
   if(size.singleLayer)return {kind:'size',label:size.label,color:'',hasColors:false};
   const active=activeLabels(doc),selected=colors.filter(({label})=>active.has(normalize(label)));
   return {kind:'size',label:size.label,color:selected.length===1?selected[0].label:'',hasColors:colors.length>0};
  }
  const color=colors.find(({control})=>control.contains(target));
  if(color&&color.control.getAttribute('aria-disabled')!=='true'&&color.control.getAttribute('disabled')===null){
   return {kind:'color',label:color.label,image:color.image,hasSizes:sizes.length>0};
  }
  return null;
 }
 globalThis.OPProcurementDOM={scan,activeLabels,pageOptions,skuOptionAt,skuImageSources,operatedSpec,fillSkuQuantity};
})();
