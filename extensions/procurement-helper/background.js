import './core.js';
import {hostPattern, registerWorkbench, workbenchTab} from './connection.js';
import {expirePluginSession, handlePluginSession, readPluginSession} from './plugin-session.js';

const {snapshot, offerId} = globalThis.OPProcurement;
const loginMessage = '请在采购助手设置中登录工作台员工账号。';
const taskKey = id => 'task:' + id;
const pending = new Map();

// Serialize changes to a tab's selected account with actions from that tab.
function inTab(id, operation) {
  const next = (pending.get(id) || Promise.resolve()).then(operation, operation);
  pending.set(id, next);
  return next.finally(() => { if (pending.get(id) === next) pending.delete(id); });
}

async function assertSession(session) {
  if ((await readPluginSession())?.token !== session.token) throw Error('采购助手账号已变更，请重新查询。');
}

async function relay(session, request, sourceTab) {
  const tab = sourceTab || await workbenchTab(session.origin);
  if (new URL(tab.url).origin !== session.origin) throw Error('工作台地址已变更，请重新连接。');
  await assertSession(session);
  const response = await chrome.tabs.sendMessage(tab.id, {...request, origin:session.origin, token:session.token}, {frameId:0});
  if (response?.status === 401) {
    await expirePluginSession(session.token);
    throw Error(loginMessage);
  }
  await assertSession(session);
  if (!response) throw Error('无法连接工作台，请刷新后重试。');
  return response;
}

function verifiedSnapshot(value, account, productId) {
  const result = snapshot(value);
  if (result.account !== account || result.offerId !== productId) throw Error('工作台返回的采购清单与当前货源不一致。');
  return result;
}

async function checkPinned(session, task, sourceTab) {
  const selection = task.candidateGroup ? {candidateGroup:task.candidateGroup, candidateKey:task.candidateKey, leaseId:task.leaseId} : {};
  const response = await relay(session, {type:'GET_PURCHASE_OFFER', account:task.account, productId:task.offerId, gifts:task.gifts, shop:task.shop, ...selection}, sourceTab);
  if (!response.ok) throw Error(response.error || '无法读取当前货源。');
  if (response.result.found) {
    const current = verifiedSnapshot(response.result.snapshot, task.account, task.offerId);
    if (current.candidateGroup !== task.candidateGroup || current.candidateKey !== task.candidateKey || current.leaseId !== task.leaseId) throw Error('工作台没有确认本次选用的采购清单，请刷新采购汇总后重新打开。');
    const quantities = new Map(current.variants.map(v => [v.spec, v.quantity]));
    if (task.variants.every(v => (quantities.get(v.spec) || 0) >= v.quantity)) return;
  }
  throw Error('该货源的采购需求已变更，请刷新采购汇总后重新打开。');
}

async function openSnapshot(message, sender, session) {
  if (!session) throw Error(loginMessage);
  const sourceTab = await chrome.tabs.get(sender.tab.id);
  const identity = await chrome.tabs.sendMessage(sourceTab.id, {type:'WORKBENCH_USER', origin:session.origin}, {frameId:0});
  if (!identity?.ok || identity.result?.id !== session.user.id) throw Error('请在工作台和采购助手中登录同一员工账号后打开清单。');
  const task = snapshot(message.payload);
  if (!/^[1-9]\d*$/.test(task.account)) throw Error('妙手账号无效。');
  Object.assign(task, {direct:false, taskId:crypto.randomUUID(), accountName:String(message.payload.accountName || ''), shop:String(message.payload.shop || ''), gifts:message.payload.gifts === true});
  await checkPinned(session, task, sourceTab);
  const tab = await chrome.tabs.create({url:'about:blank', active:true});
  try {
    await chrome.storage.session.set({[taskKey(tab.id)]:{token:session.token, task}});
    await chrome.tabs.update(tab.id, {url:task.url});
  } catch (error) {
    await chrome.tabs.remove(tab.id);
    throw error;
  }
  return {ok:true};
}

async function lookup(message, key, productId, session, previous) {
  if (!session) return {ok:true, task:null, reason:loginMessage};
  if (previous && !previous.direct) {
    await checkPinned(session, previous);
    return {ok:true, task:previous, connectURL:session.origin};
  }
  await chrome.storage.session.remove(key);
  const {includeGifts = false} = await chrome.storage.local.get('includeGifts');
  const response = await relay(session, {type:'GET_WORKSPACE_OFFERS', productId, gifts:includeGifts});
  if (!response.ok) throw Error(response.error || '采购查询失败。');
  const matches = response.result.matches;
  const selectedAccount = message.account || (!message.refresh && previous?.account);
  const selected = selectedAccount ? matches.find(m => m.account === selectedAccount) : matches.length === 1 ? matches[0] : null;
  if (!selected || selected.busy) {
    return {ok:true, task:null, choices:matches.map(({account, name, busy}) => ({account, name, busy:!!busy})),
      reason:!matches.length ? '授权店铺中没有此货源的待采购需求。' : '请选择要查看的采购清单。'};
  }
  const task = {...verifiedSnapshot(selected.snapshot, selected.account, productId), direct:true, gifts:includeGifts,
    taskId:crypto.randomUUID(), accountName:selected.name};
  await assertSession(session);
  await chrome.storage.session.set({[key]:{token:session.token, task}});
  return {ok:true, task, connectURL:session.origin};
}

function taskRequest(message, task) {
  const context = {account:task.account, productId:task.offerId};
  switch (message.type) {
    case 'REPORT_SUPPLIER': {
      const name = String(message.name || '').trim();
      if (!name || name.length > 120) throw Error('厂家名称无效');
      return {...context, type:'SAVE_CAPTURED_SUPPLIER', name};
    }
    case 'REPORT_SOURCE_STATUS':
      if (!['valid','invalid'].includes(message.state)) throw Error('无效货源状态');
      return {...context, type:'SAVE_SOURCE_STATUS', state:message.state, reason:message.reason, evidence:message.evidence};
    case 'GET_PROCUREMENT_MAPPING':
      return {...context, type:'GET_PURCHASE_MAPPING'};
    case 'PUT_PROCUREMENT_MAPPING':
      return {...context, type:'PUT_PURCHASE_MAPPING', mapping:message.mapping, revision:message.revision};
    default:
      throw Error('不支持的消息');
  }
}

async function dispatch(message, sender) {
  if (sender.id !== chrome.runtime.id) throw Error('无效的扩展来源');
  if (['PLUGIN_SESSION','PLUGIN_LOGIN','PLUGIN_LOGOUT'].includes(message.type)) {
    if (sender.url !== chrome.runtime.getURL('options.html')) throw Error('请从采购助手设置管理账号。');
    return handlePluginSession(message);
  }
  if (!sender.tab || sender.frameId !== 0) throw Error('无效页面');
  const origin = new URL(sender.url).origin;
  if (message.type === 'BRIDGE_STATUS' || message.type === 'OPEN_PROCUREMENT') {
    const {workbenchOrigin} = await chrome.storage.local.get('workbenchOrigin');
    if (origin !== workbenchOrigin) throw Error('请在采购助手设置中连接此工作台。');
    const session = await readPluginSession();
    if (!session || session.origin !== origin) throw Error(loginMessage);
    if (message.type === 'BRIDGE_STATUS') return {ok:true, version:chrome.runtime.getManifest().version};
    return openSnapshot(message, sender, session);
  }
  const productId = offerId(sender.url);
  if (!productId || origin !== 'https://detail.1688.com') throw Error('无效货源页面');
  if (message.type === 'OPEN_PLUGIN_SETTINGS') {
    await chrome.runtime.openOptionsPage();
    return {ok:true};
  }
  if (message.type === 'RECORD_COLLECT_CLICK') {
    const session=await readPluginSession();
    if(!session)throw Error(loginMessage);
    return relay(session,{type:message.type,productId,id:message.id});
  }
  return inTab(sender.tab.id, async () => {
    const key = taskKey(sender.tab.id);
    const [session, data] = await Promise.all([readPluginSession(), chrome.storage.session.get(key)]);
    const entry = data[key];
    const task = entry?.task?.offerId === productId && session && entry.token === session.token ? entry.task : null;
    if (message.type === 'GET_PROCUREMENT') return lookup(message, key, productId, session, task);
    if (!task || message.taskId !== task.taskId) throw Error('采购清单已变更，请重新查询。');
    if (task.candidateGroup) await checkPinned(session, task);
    if (message.type === 'CHECK_PROCUREMENT_TASK') return {ok:true};
    return relay(session, taskRequest(message, task));
  });
}

chrome.runtime.onConnect?.addListener(port => {
  if(port.name!=='collect-presence')return;
  const source=port.sender, productId=offerId(source?.url||'');
  if(source?.id!==chrome.runtime.id||source.frameId!==0||!source.tab||!productId){port.disconnect();return}
  let relayPort, closed=false;
  port.onDisconnect.addListener(()=>{closed=true;relayPort?.disconnect()});
  void (async()=>{
    const session=await readPluginSession();
    if(!session)throw Error(loginMessage);
    const tab=await workbenchTab(session.origin);
    await assertSession(session);
    if(closed)return;
    relayPort=chrome.tabs.connect(tab.id,{name:'collect-presence',frameId:0});
    relayPort.onDisconnect.addListener(()=>{if(!closed)port.disconnect()});
    relayPort.onMessage.addListener(message=>{if(!closed)port.postMessage(message)});
    relayPort.postMessage({origin:session.origin,productId,token:session.token});
  })().catch(error=>{
    if(!closed){port.postMessage({error:error.message});port.disconnect()}
  });
});
chrome.runtime.onMessage.addListener((message, sender, reply) => {
  dispatch(message, sender).then(reply, error => reply({ok:false, error:error.message}));
  return true;
});
chrome.tabs.onRemoved.addListener(id => { void inTab(id, () => chrome.storage.session.remove(taskKey(id))); });
chrome.storage.onChanged.addListener((changes, area) => {
  if (area !== 'session' || !changes.pluginSession) return;
  const previous = changes.pluginSession.oldValue;
  if (previous) void discardSessionTasks(previous.token);
  void chrome.tabs.query({url:'https://detail.1688.com/offer/*'}).then(tabs =>
    Promise.allSettled(tabs.map(tab => chrome.tabs.sendMessage(tab.id, {type:'PLUGIN_SESSION_CHANGED'}, {frameId:0}))));
});

async function discardSessionTasks(token) {
  const entries = await chrome.storage.session.get(null);
  await Promise.all(Object.entries(entries)
    .filter(([key, value]) => key.startsWith('task:') && value.token === token)
    .map(([key]) => inTab(Number(key.slice(5)), async () => {
      if ((await chrome.storage.session.get(key))[key]?.token === token) await chrome.storage.session.remove(key);
    })));
}

async function repairRegistration() {
  const {workbenchOrigin} = await chrome.storage.local.get('workbenchOrigin');
  if (workbenchOrigin && await chrome.permissions.contains({origins:[hostPattern(workbenchOrigin)]})) await registerWorkbench(chrome, workbenchOrigin);
}
chrome.runtime.onInstalled.addListener(() => { void repairRegistration().catch(() => {}); });
chrome.runtime.onStartup.addListener(() => { void repairRegistration().catch(() => {}); });
