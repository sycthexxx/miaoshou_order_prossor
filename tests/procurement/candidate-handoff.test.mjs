import test from 'node:test';
import assert from 'node:assert/strict';
import {candidateHandoff, procurementHandoff} from '../../web/src/lib/procurement-handoff.js';
import {filterProcurementByOrderDate} from '../../web/src/lib/procurement-orders.js';

const stamp='2026-12-01T09:00:00Z';
const offer={key:'["1688","","980598180661"]',source:'1688',sourceItemId:'980598180661',url:'http://detail.1688.com/offer/980598180661.html'};
const pdd={key:'["yangkeduo","","847680298472"]',source:'yangkeduo',sourceItemId:'847680298472',url:'http://mobile.yangkeduo.com/goods.html?goods_id=847680298472'};
const group={
 key:'unresolved:多个候选货源，待确认:["tiktok","shop","product"]',title:'保暖裤',reason:'多个候选货源，待确认',
 sourceCandidates:[offer,pdd],quantity:18,variants:[
  {spec:'灰色,L',quantity:12,lines:[{packageId:'first',itemId:'private',quantity:12,orderedAt:'2026-12-01'}]},
  {spec:'咖啡色,M',quantity:6,lines:[{packageId:'second',itemId:'private',quantity:6,orderedAt:'2026-11-30'}]}
 ]
};

test('one selected candidate carries this card and respects its date filter',()=>{
 const before=structuredClone(group);
 const handoff=candidateHandoff(group,offer,21,'2',stamp);
 assert.equal(handoff.url,'https://detail.1688.com/offer/980598180661.html');
 assert.deepEqual([handoff.candidateGroup,handoff.candidateKey,handoff.leaseId],[group.key,offer.key,21]);
 assert.deepEqual(handoff.variants,[{spec:'灰色,L',quantity:12},{spec:'咖啡色,M',quantity:6}]);
 assert.equal(JSON.stringify(handoff).includes('private'),false);
 const [today]=filterProcurementByOrderDate({groups:[group]},'2026-12-01','2026-12-01').groups;
 assert.deepEqual(candidateHandoff(today,offer,21,'2',stamp).variants,[{spec:'灰色,L',quantity:12}]);
 assert.equal(procurementHandoff([group],group,'2',stamp),null);
 assert.deepEqual(group,before);
});

test('only the selected authorized candidate and valid lease produce a 1688 handoff',()=>{
 assert.equal(candidateHandoff(group,pdd,21,'2',stamp),null);
 assert.equal(candidateHandoff(group,{...offer,key:'different'},21,'2',stamp),null);
 assert.equal(candidateHandoff(group,offer,0,'2',stamp),null);
 const wrongId={...offer,sourceItemId:'123'};
 assert.equal(candidateHandoff({...group,sourceCandidates:[wrongId]},wrongId,21,'2',stamp),null);
});
