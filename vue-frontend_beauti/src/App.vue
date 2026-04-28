<script setup>
import { computed, nextTick, onMounted, ref } from 'vue'
import api from './api'

const username = ref(localStorage.getItem('username') || '')
const password = ref('')
const registerEmail = ref('')
const registerCaptcha = ref('')
const registerPassword = ref('')
const registerLoading = ref(false)
const captchaLoading = ref(false)
const authLoading = ref(false)
const authMode = ref(localStorage.getItem('token') ? 'chat' : 'login')
const authError = ref('')

const sessions = ref({})
const currentSessionId = ref(null)
const tempSession = ref(false)
const currentMessages = ref([])
const inputMessage = ref('')
const sending = ref(false)
const selectedModel = ref('1')
const isStreaming = ref(true)
const messagesRef = ref(null)
const uploadRef = ref(null)
const uploading = ref(false)

const pointerX = ref(window.innerWidth / 2)
const pointerY = ref(window.innerHeight / 2)

const sessionList = computed(() => Object.values(sessions.value))

const canSend = computed(() => inputMessage.value.trim() && !sending.value)

function setGlow(event) {
  pointerX.value = event.clientX
  pointerY.value = event.clientY
  document.documentElement.style.setProperty('--pointer-x', `${event.clientX}px`)
  document.documentElement.style.setProperty('--pointer-y', `${event.clientY}px`)
}

function parseHistoryItems(items = []) {
  return items.map((item) => ({
    role: item.is_user ? 'user' : 'assistant',
    content: item.content || ''
  }))
}

async function login() {
  if (!username.value.trim() || !password.value.trim()) {
    authError.value = '请输入用户名和密码'
    return
  }
  authError.value = ''
  authLoading.value = true
  try {
    const response = await api.post('/user/login', {
      username: username.value.trim(),
      password: password.value
    })
    if (response.data?.status_code === 1000 && response.data?.token) {
      localStorage.setItem('token', response.data.token)
      localStorage.setItem('username', username.value.trim())
      authMode.value = 'chat'
      password.value = ''
      await loadSessions()
    } else {
      authError.value = response.data?.status_msg || '登录失败'
    }
  } catch (error) {
    authError.value = error.response?.data?.status_msg || '登录失败，请检查后端服务'
  } finally {
    authLoading.value = false
  }
}

async function sendCaptcha() {
  if (!registerEmail.value.trim()) {
    authError.value = '请输入邮箱地址'
    return
  }
  authError.value = ''
  captchaLoading.value = true
  try {
    const response = await api.post('/user/captcha', {
      email: registerEmail.value.trim()
    })
    if (response.data?.status_code !== 1000) {
      authError.value = response.data?.status_msg || '验证码发送失败'
    } else {
      authError.value = '验证码已发送，请查收邮箱'
    }
  } catch (_error) {
    authError.value = '验证码发送失败，请稍后重试'
  } finally {
    captchaLoading.value = false
  }
}

async function register() {
  if (!registerEmail.value.trim() || !registerPassword.value.trim() || !registerCaptcha.value.trim()) {
    authError.value = '请完整填写邮箱、验证码和密码'
    return
  }
  authError.value = ''
  registerLoading.value = true
  try {
    const response = await api.post('/user/register', {
      email: registerEmail.value.trim(),
      captcha: registerCaptcha.value.trim(),
      password: registerPassword.value
    })
    if (response.data?.status_code === 1000 && response.data?.token) {
      localStorage.setItem('token', response.data.token)
      localStorage.setItem('username', registerEmail.value.trim())
      username.value = registerEmail.value.trim()
      password.value = ''
      registerPassword.value = ''
      registerCaptcha.value = ''
      authMode.value = 'chat'
      await loadSessions()
    } else {
      authError.value = response.data?.status_msg || '注册失败'
    }
  } catch (_error) {
    authError.value = '注册失败，请检查参数'
  } finally {
    registerLoading.value = false
  }
}

function logout() {
  localStorage.removeItem('token')
  authMode.value = 'login'
  sessions.value = {}
  currentSessionId.value = null
  currentMessages.value = []
}

function triggerUpload() {
  if (uploadRef.value) uploadRef.value.click()
}

async function uploadFile(event) {
  const file = event.target.files?.[0]
  if (!file) return
  const name = file.name.toLowerCase()
  if (!name.endsWith('.md') && !name.endsWith('.txt')) {
    currentMessages.value.push({ role: 'assistant', content: '仅支持上传 .md 或 .txt 文件' })
    event.target.value = ''
    return
  }

  const formData = new FormData()
  formData.append('file', file)
  uploading.value = true
  try {
    const response = await api.post('/file/upload', formData, {
      headers: {
        'Content-Type': 'multipart/form-data'
      }
    })
    if (response.data?.status_code === 1000) {
      currentMessages.value.push({
        role: 'assistant',
        content: `文件上传成功：${file.name}`
      })
    } else {
      currentMessages.value.push({
        role: 'assistant',
        content: `文件上传失败：${response.data?.status_msg || '未知错误'}`
      })
    }
  } catch (_error) {
    currentMessages.value.push({
      role: 'assistant',
      content: '文件上传失败，请稍后重试'
    })
  } finally {
    uploading.value = false
    event.target.value = ''
    await nextTick()
    scrollToBottom()
  }
}

async function loadSessions() {
  try {
    const response = await api.get('/AI/chat/sessions')
    if (response.data?.status_code === 1000 && Array.isArray(response.data.sessions)) {
      const mapped = {}
      response.data.sessions.forEach((item) => {
        const sid = String(item.sessionId)
        mapped[sid] = {
          id: sid,
          name: item.name || `会话 ${sid}`,
          messages: []
        }
      })
      sessions.value = mapped
      const latest = response.data.sessions[0]
      if (latest) {
        await switchSession(String(latest.sessionId))
      } else {
        createNewSession()
      }
    }
  } catch (_error) {
    createNewSession()
  }
}

function createNewSession() {
  tempSession.value = true
  currentSessionId.value = 'temp'
  currentMessages.value = []
}

async function switchSession(sessionId) {
  const sid = String(sessionId)
  if (!sessions.value[sid]) return

  currentSessionId.value = sid
  tempSession.value = false
  if (sessions.value[sid].messages.length === 0) {
    try {
      const response = await api.post('/AI/chat/history', { sessionId: sid })
      if (response.data?.status_code === 1000 && Array.isArray(response.data.history)) {
        sessions.value[sid].messages = parseHistoryItems(response.data.history)
      }
    } catch (_error) {
      sessions.value[sid].messages = []
    }
  }
  currentMessages.value = [...sessions.value[sid].messages]
  await nextTick()
  scrollToBottom()
}

async function sendNormal(question) {
  if (tempSession.value) {
    const response = await api.post('/AI/chat/send-new-session', {
      question,
      modelType: selectedModel.value
    })
    if (response.data?.status_code !== 1000) {
      throw new Error(response.data?.status_msg || '发送失败')
    }
    const sid = String(response.data.sessionId)
    const aiText = response.data.Information || ''
    sessions.value[sid] = {
      id: sid,
      name: `会话 ${sid}`,
      messages: [{ role: 'user', content: question }, { role: 'assistant', content: aiText }]
    }
    currentSessionId.value = sid
    tempSession.value = false
    currentMessages.value = [...sessions.value[sid].messages]
    return
  }

  const sid = currentSessionId.value
  if (!sid || !sessions.value[sid]) throw new Error('会话不存在')
  const response = await api.post('/AI/chat/send', {
    question,
    modelType: selectedModel.value,
    sessionId: sid
  })
  if (response.data?.status_code !== 1000) {
    throw new Error(response.data?.status_msg || '发送失败')
  }
  const aiText = response.data.Information || ''
  sessions.value[sid].messages.push({ role: 'assistant', content: aiText })
  currentMessages.value = [...sessions.value[sid].messages]
}

async function sendStream(question) {
  const url = tempSession.value ? '/api/v1/AI/chat/send-stream-new-session' : '/api/v1/AI/chat/send-stream'
  const token = localStorage.getItem('token') || ''
  const body = tempSession.value
    ? { question, modelType: selectedModel.value }
    : { question, modelType: selectedModel.value, sessionId: currentSessionId.value }

  const aiMessage = { role: 'assistant', content: '', streaming: true }
  currentMessages.value.push(aiMessage)
  const aiIndex = currentMessages.value.length - 1

  const response = await fetch(url, {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      Authorization: `Bearer ${token}`
    },
    body: JSON.stringify(body)
  })
  if (!response.ok || !response.body) throw new Error('流式连接失败')

  const reader = response.body.getReader()
  const decoder = new TextDecoder()
  let buffer = ''

  while (true) {
    const { done, value } = await reader.read()
    if (done) break
    buffer += decoder.decode(value, { stream: true })
    const lines = buffer.split('\n')
    buffer = lines.pop() || ''
    for (const line of lines) {
      const trimmed = line.trim()
      if (!trimmed || !trimmed.startsWith('data:')) continue
      const data = trimmed.slice(5).trim()
      if (data === '[DONE]') continue
      if (data.startsWith('{')) {
        try {
          const parsed = JSON.parse(data)
          if (parsed.sessionId && tempSession.value) {
            const sid = String(parsed.sessionId)
            sessions.value[sid] = {
              id: sid,
              name: `会话 ${sid}`,
              messages: []
            }
            currentSessionId.value = sid
            tempSession.value = false
          }
          continue
        } catch (_error) {
          // not a json payload
        }
      }
      currentMessages.value[aiIndex].content += data
      await nextTick()
      scrollToBottom()
    }
  }

  const sid = currentSessionId.value
  if (sid) {
    const baseMessages = tempSession.value ? [] : (sessions.value[sid]?.messages || [])
    const userMessage = { role: 'user', content: question }
    const assistantMessage = { role: 'assistant', content: currentMessages.value[aiIndex].content }
    sessions.value[sid] = {
      id: sid,
      name: sessions.value[sid]?.name || `会话 ${sid}`,
      messages: [...baseMessages, userMessage, assistantMessage]
    }
  }
}

async function sendMessage() {
  const question = inputMessage.value.trim()
  if (!question || sending.value) return
  inputMessage.value = ''
  currentMessages.value.push({ role: 'user', content: question })
  await nextTick()
  scrollToBottom()

  if (!tempSession.value && currentSessionId.value && sessions.value[currentSessionId.value]) {
    sessions.value[currentSessionId.value].messages.push({ role: 'user', content: question })
  }

  sending.value = true
  try {
    if (isStreaming.value) {
      await sendStream(question)
    } else {
      await sendNormal(question)
    }
  } catch (error) {
    currentMessages.value.push({
      role: 'assistant',
      content: `请求失败：${error.message || '请稍后重试'}`
    })
  } finally {
    sending.value = false
    await nextTick()
    scrollToBottom()
  }
}

function scrollToBottom() {
  if (messagesRef.value) {
    messagesRef.value.scrollTop = messagesRef.value.scrollHeight
  }
}

onMounted(async () => {
  document.documentElement.style.setProperty('--pointer-x', `${pointerX.value}px`)
  document.documentElement.style.setProperty('--pointer-y', `${pointerY.value}px`)
  if (localStorage.getItem('token')) {
    await loadSessions()
  }
  window.addEventListener('pointermove', setGlow)
})
</script>

<template>
  <div class="app-shell">
    <div class="mouse-glow"></div>
    <div v-if="authMode === 'login'" class="auth-card">
      <h1>GopherAI</h1>
      <p>登录后开始你的智能对话</p>
      <input v-model="username" type="text" placeholder="用户名" />
      <input v-model="password" type="password" placeholder="密码" @keydown.enter="login" />
      <button :disabled="authLoading" @click="login">{{ authLoading ? '登录中...' : '登录' }}</button>
      <button class="link-btn" @click="authMode = 'register'; authError = ''">没有账号？去注册</button>
      <small v-if="authError" class="error">{{ authError }}</small>
    </div>
    <div v-else-if="authMode === 'register'" class="auth-card">
      <h1>注册账号</h1>
      <p>邮箱 + 验证码 + 密码</p>
      <input v-model="registerEmail" type="email" placeholder="邮箱" />
      <div class="captcha-line">
        <input
          v-model="registerCaptcha"
          type="text"
          placeholder="邮箱验证码"
          @keydown.enter="register"
        />
        <button :disabled="captchaLoading" @click="sendCaptcha">
          {{ captchaLoading ? '发送中' : '获取验证码' }}
        </button>
      </div>
      <input
        v-model="registerPassword"
        type="password"
        placeholder="设置密码"
        @keydown.enter="register"
      />
      <button :disabled="registerLoading" @click="register">
        {{ registerLoading ? '注册中...' : '注册并登录' }}
      </button>
      <button class="link-btn" @click="authMode = 'login'; authError = ''">已有账号？返回登录</button>
      <small v-if="authError" class="error">{{ authError }}</small>
    </div>

    <div v-else class="chat-shell">
      <header class="top-bar panel">
        <div class="brand-wrap">
          <div class="brand">GopherAI Chat</div>
          <div class="brand-sub">层次化菜单交互界面</div>
        </div>
        <div class="actions">
          <button class="logout-btn" @click="logout">退出</button>
        </div>
      </header>

      <section class="chat-layout">
        <aside class="left-menu panel">
          <div class="menu-title">Menus</div>
          <nav class="menu-list">
            <button class="menu-item active">聊天中心</button>
            <button class="menu-item" @click="triggerUpload">
              {{ uploading ? '上传中...' : '上传知识库' }}
            </button>
            <button class="menu-item" @click="createNewSession">新建会话</button>
          </nav>
          <input
            ref="uploadRef"
            type="file"
            accept=".md,.txt,text/plain,text/markdown"
            class="hidden-input"
            @change="uploadFile"
          />

          <div class="session-block">
            <div class="session-head">
              <span>历史会话</span>
            </div>
            <ul>
              <li
                v-for="session in sessionList"
                :key="session.id"
                :class="{ active: currentSessionId === session.id }"
                @click="switchSession(session.id)"
              >
                {{ session.name }}
              </li>
            </ul>
          </div>
        </aside>

        <div class="center-column">
          <div class="chat-toolbar panel">
            <div class="toolbar-group">
              <label>模型</label>
              <select v-model="selectedModel">
                <option value="1">阿里百炼</option>
                <option value="2">阿里百炼 RAG</option>
                <option value="3">阿里百炼 MCP</option>
              </select>
            </div>
            <div class="toolbar-group">
              <label class="stream-toggle">
                <input v-model="isStreaming" type="checkbox" />
                流式输出
              </label>
            </div>
          </div>

          <main class="messages panel" ref="messagesRef">
            <div
              v-for="(message, idx) in currentMessages"
              :key="idx"
              class="bubble"
              :class="message.role === 'user' ? 'user' : 'ai'"
            >
              <div class="role-tag">{{ message.role === 'user' ? '你' : 'AI' }}</div>
              <div class="content">{{ message.content }}</div>
            </div>
          </main>

          <footer class="composer panel">
            <textarea
              v-model="inputMessage"
              placeholder="输入消息，Enter 发送"
              @keydown.enter.exact.prevent="sendMessage"
            ></textarea>
            <button :disabled="!canSend" @click="sendMessage">
              {{ sending ? '发送中...' : '发送' }}
            </button>
          </footer>
        </div>

        <aside class="right-panel panel">
          <div class="menu-title">状态概览</div>
          <div class="status-item">
            <span>当前模型</span>
            <b>{{ selectedModel }}</b>
          </div>
          <div class="status-item">
            <span>会话数量</span>
            <b>{{ sessionList.length }}</b>
          </div>
          <div class="status-item">
            <span>消息数量</span>
            <b>{{ currentMessages.length }}</b>
          </div>
        </aside>
      </section>
    </div>
  </div>
</template>

<style scoped>
.app-shell {
  min-height: 100vh;
  color: #d6e4ff;
  background:
    radial-gradient(circle at 20% 20%, #2b2f77 0%, transparent 28%),
    radial-gradient(circle at 80% 80%, #11385d 0%, transparent 35%),
    linear-gradient(140deg, #0a1022, #101b3c 45%, #0e1937);
  position: relative;
  overflow: hidden;
}

.mouse-glow {
  pointer-events: none;
  position: fixed;
  inset: 0;
  background: radial-gradient(
    480px circle at var(--pointer-x) var(--pointer-y),
    rgba(117, 190, 255, 0.2),
    rgba(111, 75, 255, 0.07) 35%,
    transparent 75%
  );
  z-index: 0;
}

.auth-card {
  width: min(440px, 90vw);
  margin: 15vh auto;
  position: relative;
  z-index: 2;
  display: grid;
  gap: 14px;
  padding: 32px;
  border-radius: 20px;
  background: rgba(12, 22, 49, 0.72);
  backdrop-filter: blur(12px);
  border: 1px solid rgba(151, 190, 255, 0.28);
}

.auth-card h1 {
  margin: 0;
  font-size: 34px;
}

.auth-card p {
  margin: 0 0 4px;
  color: #b1c7f5;
}

.auth-card input,
.composer textarea,
select {
  background: rgba(11, 25, 56, 0.76);
  border: 1px solid rgba(137, 164, 255, 0.35);
  color: #e8f2ff;
  border-radius: 12px;
  padding: 11px 14px;
  outline: none;
}

.auth-card button,
.composer button,
.dock-head button,
.logout-btn {
  border: none;
  border-radius: 12px;
  background: linear-gradient(135deg, #61ceff, #7d68ff 55%, #9f53ff);
  color: #f4f7ff;
  cursor: pointer;
  font-weight: 600;
}

.auth-card button {
  height: 44px;
}

.link-btn {
  background: rgba(95, 137, 255, 0.16) !important;
  border: 1px solid rgba(145, 186, 255, 0.35) !important;
}

.captcha-line {
  display: flex;
  gap: 8px;
}

.captcha-line input {
  flex: 1;
}

.captcha-line button {
  white-space: nowrap;
  padding: 0 12px;
}

.error {
  color: #ff8f98;
}

.chat-shell {
  position: relative;
  z-index: 2;
  display: flex;
  flex-direction: column;
  min-height: 100vh;
  padding: 14px;
  gap: 12px;
}

.panel {
  background: rgba(8, 20, 52, 0.68);
  border: 1px solid rgba(125, 171, 255, 0.24);
  border-radius: 16px;
  backdrop-filter: blur(10px);
}

.top-bar {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 14px 18px;
}

.brand-wrap {
  display: grid;
  gap: 2px;
}

.brand-sub {
  font-size: 12px;
  color: #a9c4f7;
}

.brand {
  font-size: 20px;
  font-weight: 700;
}

.actions {
  display: flex;
  align-items: center;
  gap: 10px;
}

.stream-toggle {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}

.chat-layout {
  display: grid;
  grid-template-columns: 240px minmax(0, 1fr) 220px;
  gap: 12px;
  min-height: calc(100vh - 94px);
}

.left-menu,
.right-panel {
  padding: 12px;
  display: flex;
  flex-direction: column;
}

.menu-title {
  font-size: 13px;
  color: #9ab7ef;
  margin-bottom: 10px;
}

.menu-list {
  display: grid;
  gap: 8px;
}

.menu-item {
  border: 1px solid rgba(158, 195, 255, 0.2);
  background: rgba(92, 127, 218, 0.15);
  color: #dcebff;
  border-radius: 10px;
  padding: 10px;
  text-align: left;
  cursor: pointer;
}

.menu-item.active {
  background: rgba(101, 146, 255, 0.35);
}

.session-block {
  margin-top: 14px;
  min-height: 0;
  display: flex;
  flex-direction: column;
  flex: 1;
}

.session-head {
  margin-bottom: 8px;
}

.session-block ul {
  margin: 0;
  padding: 0;
  list-style: none;
  display: grid;
  gap: 6px;
  overflow-y: auto;
}

.session-block li {
  padding: 8px 10px;
  border-radius: 10px;
  cursor: pointer;
  background: rgba(81, 115, 218, 0.14);
  border: 1px solid transparent;
}

.session-block li.active {
  border-color: rgba(171, 210, 255, 0.75);
  background: rgba(98, 140, 255, 0.34);
}

.center-column {
  display: grid;
  grid-template-rows: auto minmax(0, 1fr) auto;
  gap: 12px;
  min-height: 0;
}

.chat-toolbar {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 10px 14px;
}

.toolbar-group {
  display: inline-flex;
  align-items: center;
  gap: 8px;
}

.messages {
  display: flex;
  flex-direction: column;
  gap: 14px;
  min-height: 0;
  overflow-y: auto;
  padding: 16px;
}

.bubble {
  max-width: min(74%, 860px);
  border-radius: 16px;
  padding: 12px 14px;
  border: 1px solid transparent;
  backdrop-filter: blur(8px);
}

.bubble.user {
  align-self: flex-end;
  background: linear-gradient(135deg, rgba(113, 142, 255, 0.9), rgba(124, 90, 255, 0.88));
  border-color: rgba(199, 219, 255, 0.25);
  box-shadow: 0 12px 36px rgba(83, 105, 245, 0.3);
}

.bubble.ai {
  align-self: flex-start;
  background: rgba(9, 29, 69, 0.7);
  border-color: rgba(127, 171, 255, 0.22);
}

.role-tag {
  font-size: 12px;
  margin-bottom: 6px;
  opacity: 0.85;
}

.content {
  white-space: pre-wrap;
  word-break: break-word;
  line-height: 1.65;
}

.composer {
  display: flex;
  gap: 10px;
  padding: 12px;
}

.composer textarea {
  min-height: 56px;
  max-height: 130px;
  flex: 1;
  resize: vertical;
}

.composer button {
  min-width: 110px;
}

.upload-btn {
  height: 34px;
  padding: 0 12px;
}

.hidden-input {
  display: none;
}

.right-panel {
  gap: 8px;
}

.status-item {
  display: flex;
  justify-content: space-between;
  background: rgba(85, 120, 215, 0.12);
  border: 1px solid rgba(120, 165, 255, 0.2);
  border-radius: 10px;
  padding: 10px;
}

@media (max-width: 900px) {
  .chat-layout {
    grid-template-columns: 1fr;
  }

  .right-panel {
    order: 2;
  }

  .left-menu {
    order: 3;
  }

  .bubble {
    max-width: 88%;
  }
}
</style>
