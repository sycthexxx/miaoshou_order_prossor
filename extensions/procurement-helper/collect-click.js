(()=>{
 const group='.earth-wxt-collect-panel-button-group';
 function observe(onClick){
  if(typeof chrome.dom?.openOrClosedShadowRoot!=='function')return;
  const roots=new WeakSet();
  function register(element){
   if(!element.localName?.includes('-'))return;
   const root=chrome.dom.openOrClosedShadowRoot(element);
   if(!root||roots.has(root))return;
   roots.add(root);
   root.addEventListener('click',event=>{
    if(!event.isTrusted)return;
    const button=event.composedPath().find(node=>node.localName==='button');
    if(!button||button.disabled||button.getAttribute('aria-disabled')==='true')return;
    if(button.closest(group)&&button.textContent.trim()==='采集此商品')onClick();
   },true);
  }
  function scan(element){
   if(element.nodeType!==1)return;
   register(element);
   for(const node of element.querySelectorAll('*'))register(node);
  }
  scan(document.documentElement);
  new MutationObserver(mutations=>{
   for(const mutation of mutations)for(const node of mutation.addedNodes)scan(node);
  }).observe(document.documentElement,{childList:true,subtree:true});
 }
 globalThis.OPCollectClick={observe};
})();
