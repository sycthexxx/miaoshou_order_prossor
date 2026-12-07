import FirstMileSync from '../components/FirstMileSync.js';
import RemoteBrowserButton from '../components/RemoteBrowserButton.js';

export const accountSections=[
  {id:'browsers',permission:'accounts',label:'妙手账户',href:'#/accounts'},
  {id:'first-mile',permission:'first-mile',label:'头程物流',href:'#/accounts/first-mile'},
  {id:'notifications',permission:'order-notifications',label:'通知记录',href:'#/accounts/notifications'}
];

export default {
  components:{FirstMileSync,RemoteBrowserButton},
  props:['api','accounts','states','busy','name','labels','section','can','assignedAccounts'],
  emits:['add','remove','action','renamed','update:name'],
  data(){
    return {restartId:null,restartMessages:{},
      memory:{},memoryTimer:null,memoryLoading:false,memoryVersion:0,editor:null,editorSaving:false,editorError:''};
  },
  computed:{
    sections(){return accountSections.filter(section=>this.can(section.permission));},
    memoryAccountKey(){
      return this.section==='browsers'?this.accounts.map(a=>a.id).join(','):'';
    }
  },
  watch:{
    memoryAccountKey:{
      immediate:true,
      handler(){this.loadMemory();}
    }
  },
  mounted(){this.memoryTimer=setInterval(()=>this.loadMemory(),10000);},
  beforeUnmount(){clearInterval(this.memoryTimer);this.memoryVersion++;},
  methods:{
    async loadMemory(){
      if(!this.memoryAccountKey||this.memoryLoading||this.editorSaving)return;
      const version=this.memoryVersion;
      this.memoryLoading=true;
      try{
        await Promise.all(this.accounts.map(async ({id})=>{
          let status;
          try{status=await this.api('/accounts/'+id+'/docker-memory');}
          catch(e){status={error:e.message};}
          if(version===this.memoryVersion)this.memory[id]=status;
        }));
      }finally{this.memoryLoading=false;}
    },
    formatLimit(bytes){
      if(bytes===0)return '不限额';
      return bytes%(1024**3)===0?bytes/(1024**3)+' GiB':bytes/(1024**2)+' MiB';
    },
    async editAccount(account,kind){
      this.editor={id:account.id,kind,value:kind==='name'?account.name:Math.ceil((this.memory[account.id]?.limitBytes||0)/(1024**2))||''};
      this.editorError='';
      await this.$nextTick();
      this.$refs.accountEditor?.showModal();
    },
    closeEditor(){
      if(this.editorSaving)return;
      this.$refs.accountEditor?.close();
      this.editor=null;
    },
    async saveAccount(){
      if(this.editorSaving)return;
      this.editorSaving=true;
      this.editorError='';
      const {id,kind,value}=this.editor;
      const rename=kind==='name';
      this.memoryVersion++;
      try{
        const result=await this.api('/accounts/'+id+(rename?'':'/docker-memory'),{
          method:'PUT',headers:{'Content-Type':'application/json'},
          body:JSON.stringify(rename?{name:value}:{limitMiB:Number(value)})
        });
        if(rename)this.$emit('renamed',id,result.name);
        else this.memory[id]=result;
        this.$refs.accountEditor?.close();
        this.editor=null;
      }catch(e){this.editorError=e.message;}
      finally{this.editorSaving=false;}
    },
    restart(account){
      if(this.busy||!window.confirm('重启「'+account.name+'」的浏览器容器？远程桌面将断开，未保存的输入会丢失。'))return;
      this.restartId=account.id;
      this.restartMessages[account.id]='';
      this.$emit('action',account,'restart-container',(ok,message)=>{
        this.restartId=null;
        this.restartMessages[account.id]=ok?'容器已重启，可以重新打开远程桌面。':message;
      });
    }
  },
  template:`<section class="accounts-view">
    <nav class="accounts-subnav" aria-label="妙手账号管理子菜单">
      <a v-for="item in sections" :key="item.id" :href="item.href"
        :aria-current="section===item.id?'page':undefined">{{item.label}}</a>
    </nav>

    <section v-if="section==='browsers'" class="panel accounts-panel" aria-labelledby="accounts-browsers-title">
      <header class="accounts-panel-heading"><h2 id="accounts-browsers-title">妙手账户</h2></header>
      <form class="account-add-form" @submit.prevent="$emit('add')">
        <input :value="name" @input="$emit('update:name',$event.target.value)" required maxlength="60"
          placeholder="账户名称，例如公司主账号" aria-label="账户名称">
        <button :disabled="!!busy||!name.trim()">添加账户</button>
      </form>
      <p v-if="!accounts.length" class="empty accounts-empty">添加账户后，在专用浏览器登录妙手并查询订单。</p>
      <div v-else class="accounts-list">
        <article v-for="account in accounts" :key="account.id" class="account-card">
          <header class="account-card-header">
            <div class="account-avatar" aria-hidden="true">{{account.name.slice(0,1)}}</div>
            <div class="account-card-identity">
              <div class="account-name-line"><h3>{{account.name}} <small>#{{account.id}}</small></h3><button type="button" class="text-button account-edit" :aria-label="'编辑名称 '+account.name" @click="editAccount(account,'name')">编辑名称</button></div>
              <span v-if="states[account.id]?.browserMode" class="account-mode">{{states[account.id].browserMode==='docker'?'容器模式':'本机模式'}}</span>
            </div>
            <span :class="['account-state',{'verified':states[account.id]?.state==='verified'}]">{{labels[states[account.id]?.state]||'连接中'}}</span>
          </header>
          <p v-if="states[account.id]?.lastVerifiedAt" class="scope-note account-verification">最近验证 {{new Date(states[account.id].lastVerifiedAt).toLocaleString()}}</p>
          <p v-if="states[account.id]?.error" role="alert" class="failure account-verification">{{states[account.id].error}}</p>
          <div class="account-docker-memory">
            <strong>Docker 内存</strong>
            <template v-if="memory[account.id]&&!memory[account.id].error">
              <span>当前占用 <b>{{memory[account.id].usage||(memory[account.id].running?'暂未读取':memory[account.id].exists?'未运行':'未创建')}}</b></span>
              <span>上限 <b>{{formatLimit(memory[account.id].limitBytes)}}</b></span>
              <button type="button" class="text-button account-edit" @click="editAccount(account,'memory')">调整上限</button>
            </template>
            <span v-else>{{memory[account.id]?.error||'读取中…'}}</span>
          </div>
          <div class="account-main-actions">
            <RemoteBrowserButton v-if="states[account.id]?.browserMode==='docker'&&can('desktop')&&assignedAccounts.some(a=>a.id===account.id)" :account="account.id" :api="api"/>
            <button v-else-if="states[account.id]?.browserMode!=='docker'" :disabled="!!busy" @click="$emit('action',account,'login')">{{busy===account.id&&!restartId?'处理中…':'打开本机登录窗口'}}</button>
            <a v-if="can('orders')&&assignedAccounts.some(a=>a.id===account.id)" class="account-desktop-link" :href="'#/orders?account='+encodeURIComponent(account.id)">查看订单</a>
          </div>
          <details class="account-more">
            <summary>更多操作</summary>
            <div class="account-main-actions">
              <button class="secondary" :disabled="!!busy" @click="$emit('action',account,'close')">关闭浏览器</button>
              <button v-if="states[account.id]?.browserMode==='docker'" class="secondary"
                :disabled="!!busy||states[account.id]?.sync?.state==='running'" @click="restart(account)">{{restartId===account.id?'重启中…':'重启 Docker 容器'}}</button>
              <button class="text-button account-delete" type="button" :disabled="!!busy" @click="$emit('remove',account)">删除账户</button>
            </div>
          </details>
          <p v-if="restartMessages[account.id]" class="scope-note account-verification" role="status">{{restartMessages[account.id]}}</p>
        </article>
      </div>
      <p class="help-note">账户名称是本地标签，请核对浏览器中的实际登录账户。各账户分别保存登录状态。使用容器时，通过远程桌面登录，开始同步前请关闭远程桌面标签页。</p>
      <dialog v-if="editor" ref="accountEditor" class="account-editor" aria-labelledby="account-editor-title" @cancel.prevent="closeEditor">
        <form @submit.prevent="saveAccount">
          <h3 id="account-editor-title">{{editor.kind==='name'?'编辑账号名称':'调整 Docker 内存上限'}}</h3>
          <label v-if="editor.kind==='name'">账号名称<input v-model.trim="editor.value" required maxlength="60" autofocus></label>
          <label v-else>内存上限（MiB）<input v-model.number="editor.value" type="number" min="6" step="1" required autofocus></label>
          <p v-if="editorError" class="failure" role="alert">{{editorError}}</p>
          <footer class="actions">
            <button type="button" class="secondary" :disabled="editorSaving" @click="closeEditor">取消</button>
            <button :disabled="editorSaving">{{editorSaving?'保存中…':'保存'}}</button>
          </footer>
        </form>
      </dialog>
    </section>

    <section v-else-if="section==='first-mile'" class="panel accounts-panel" aria-labelledby="first-mile-sync-title">
      <header class="accounts-panel-heading"><h2 id="first-mile-sync-title">头程物流自动同步</h2></header>
      <p v-if="!accounts.length" class="empty accounts-empty">请先在「妙手账户」中添加账户。</p>
      <div v-else class="accounts-detail-list">
        <FirstMileSync v-for="account in accounts" :key="account.id" :api="api" :account="account"/>
      </div>
    </section>

    <section v-else-if="section==='notifications'" class="panel accounts-panel" aria-labelledby="order-notification-title">
      <header class="accounts-panel-heading"><h2 id="order-notification-title">订单通知接收记录</h2></header>
      <p v-if="!accounts.length" class="empty accounts-empty">请先在「妙手账户」中添加账户。</p>
      <div v-else class="accounts-detail-list">
        <details v-for="account in accounts" :key="account.id" class="panel">
          <summary>{{account.name}} · {{states[account.id]?.orderEvents?.batches?.length || 0}} 批记录</summary>
          <p v-if="!states[account.id]?.orderEvents?.batches?.length" class="scope-note">暂无接收记录</p>
          <div v-else class="order-notification-table" tabindex="0" role="region" :aria-label="account.name+' 通知记录'">
            <table>
              <thead><tr><th scope="col">接收时间</th><th scope="col">来源</th><th scope="col">新增</th><th scope="col">已取消</th><th scope="col">取消中</th><th scope="col">入队消息</th></tr></thead>
              <tbody><tr v-for="(batch,index) in states[account.id].orderEvents.batches" :key="batch.receivedAt+'-'+batch.source+'-'+index">
                <td>{{new Date(batch.receivedAt).toLocaleString()}}</td>
                <td>{{batch.source==='websocket'?'WebSocket':'HTTP 查询'}}</td>
                <td>{{batch.newOrders}} 单</td><td>{{batch.cancelled}} 单</td><td>{{batch.cancelling}} 单</td><td>{{batch.accepted}} 条</td>
              </tr></tbody>
            </table>
          </div>
        </details>
      </div>
    </section>
  </section>`
};
