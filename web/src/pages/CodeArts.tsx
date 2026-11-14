import { useCallback, useEffect, useRef, useState } from 'react'
import { Check, Cloud, Copy, ExternalLink, FileUp, KeyRound, Pause, Play, Plus, RefreshCw, Trash2, X } from 'lucide-react'
import { api } from '../api'
import type { CodeArtsAccount, CodeArtsOverview, CodeArtsResult } from '../api'
import type { SessionInfo } from '../types'
import { Alert, ConfirmDialog, Modal, Spinner } from '../ui'

const message = (err: unknown) => err instanceof Error ? err.message : '操作失败'

export default function CodeArts({ session }: { session: SessionInfo }) {
  const [overview, setOverview] = useState<CodeArtsOverview | null>(null)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState<{ ok: boolean; text: string } | null>(null)
  const [busy, setBusy] = useState(false)
  const [login, setLogin] = useState<CodeArtsResult | null>(null)
  const [callback, setCallback] = useState('')
  const [rawJSON, setRawJSON] = useState('')
  const [importing, setImporting] = useState(false)
  const [deleting, setDeleting] = useState<CodeArtsAccount | null>(null)
  const [copied, setCopied] = useState(false)
  const polling = useRef(false)
  const writable = !session.read_only
  const unlocked = writable && session.dangerous_ops

  const load = useCallback(async () => {
    try {
      setOverview(await api.codeArtsAccounts())
      setError('')
    } catch (err) {
      setError(message(err))
    }
  }, [])

  useEffect(() => {
    void load()
    const timer = window.setInterval(() => void load(), 20000)
    return () => window.clearInterval(timer)
  }, [load])

  const poll = useCallback(async (id: string) => {
    if (polling.current) return
    polling.current = true
    try {
      const result = await api.codeArtsAction('oauth/poll', { session_id: id })
      if (result.status === 'done' || result.status === 'error') {
        setLogin(null)
        setNotice({ ok: result.ok, text: result.message || '授权已结束' })
        await load()
      }
    } catch (err) {
      setError(message(err))
      setLogin(null)
    } finally {
      polling.current = false
    }
  }, [load])

  useEffect(() => {
    if (!login?.session_id) return
    const id = login.session_id
    const timer = window.setInterval(() => void poll(id), 3000)
    return () => window.clearInterval(timer)
  }, [login?.session_id, poll])

  async function run(action: string, body: unknown = {}) {
    setBusy(true)
    setError('')
    try {
      const result = await api.codeArtsAction(action, body)
      setNotice({ ok: result.ok, text: result.message || (result.ok ? '操作完成' : '操作失败') })
      if (result.ok) {
        if (action === 'oauth/start') {
          setLogin(result)
          setCallback('')
        } else if (action === 'oauth/import-callback') {
          if (result.status === 'done') setLogin(null)
          else if (result.next_url) setLogin((previous) => ({ ...previous!, auth_url: result.next_url }))
          setCallback('')
        } else if (action === 'accounts/import') {
          setImporting(false)
          setRawJSON('')
        } else if (action === 'accounts/delete') {
          setDeleting(null)
        }
        await load()
      }
    } catch (err) {
      setError(message(err))
    } finally {
      setBusy(false)
    }
  }

  async function copyLink() {
    try {
      await navigator.clipboard.writeText(login?.auth_url || '')
      setCopied(true)
      window.setTimeout(() => setCopied(false), 2000)
    } catch {
      setError('无法访问剪贴板，请选中链接复制')
    }
  }

  return (
    <div className="ios-page ca-page">
      <header className="ios-page-title">
        <div><h1><Cloud size={27} aria-hidden="true" /> CodeArts</h1><p>华为云账号池</p></div>
        <div className="ios-toolbar">
          <button className="btn btn-icon" title="刷新账号" aria-label="刷新账号" onClick={() => void load()} disabled={busy}><RefreshCw size={17} /></button>
          <button className="btn" disabled={!writable || busy || !overview} onClick={() => setImporting(true)}><FileUp size={16} />导入凭证</button>
          <button className="btn btn-primary" disabled={!writable || busy || !overview} onClick={() => void run('oauth/start')}><Plus size={16} />添加账号</button>
        </div>
      </header>
      {error && <Alert kind="error">{error}</Alert>}
      {notice && <Alert kind={notice.ok ? 'ok' : 'error'} onClose={() => setNotice(null)}>{notice.text}</Alert>}
      {!overview && !error && <Spinner label="正在加载账号…" />}
      {login && <section className="ios-group">
        <div className="ios-group-head"><h2>CodeArts 授权</h2><button className="btn btn-icon" title="关闭授权" aria-label="关闭授权" onClick={() => setLogin(null)}><X size={16} /></button></div>
        <div className="url-box">{login.auth_url}</div>
        <div className="ios-toolbar">
          <a className="btn btn-primary" href={login.auth_url} target="_blank" rel="noopener noreferrer"><ExternalLink size={16} />打开授权页面</a>
          <button className="btn btn-icon" title={copied ? '已复制' : '复制链接'} aria-label="复制链接" onClick={() => void copyLink()}>{copied ? <Check size={16} /> : <Copy size={16} />}</button>
          <button className="btn" disabled={busy} onClick={() => void poll(login.session_id!)}><RefreshCw size={16} />检查授权</button>
          <Spinner label="等待授权" />
        </div>
        <form className="ca-callback" onSubmit={(event) => { event.preventDefault(); void run('oauth/import-callback', { session_id: login.session_id, callback_url: callback }) }}>
          <label htmlFor="ca-callback">回调地址</label>
          <input id="ca-callback" type="url" value={callback} onChange={(e) => setCallback(e.target.value)} placeholder="http://127.0.0.1:7863/oauth/callback?..." autoComplete="off" required />
          <button className="btn" disabled={busy || !callback.trim()}><KeyRound size={16} />提交回调</button>
        </form>
      </section>}
      {overview && <>
        <section className="ca-summary" aria-label="账号池状态">
          <div><span>全部</span><strong>{overview.stats.total}</strong></div>
          <div><span>正常</span><strong>{overview.stats.healthy}</strong></div>
          <div><span>冷却</span><strong>{overview.stats.cooling}</strong></div>
          <div><span>禁用</span><strong>{overview.stats.disabled}</strong></div>
        </section>
        <section className="ios-group">
          <div className="ios-group-head"><h2>账号</h2><div className="ios-toolbar">
            <button className="btn btn-sm" disabled={!writable || busy} onClick={() => void run('reload')}><RefreshCw size={14} />重载凭证</button>
            <button className="btn btn-sm" disabled={!writable || busy || !overview.accounts.length} onClick={() => void run('checkin')}><Check size={14} />全部签到</button>
          </div></div>
          {overview.accounts.length === 0 ? <div className="empty">暂无 CodeArts 账号</div> : <div className="table-wrap"><table>
            <thead><tr><th>账号</th><th>状态</th><th>Token 剩余</th><th>并发</th><th>操作</th></tr></thead>
            <tbody>{overview.accounts.map((account) => <tr key={account.uid}>
              <td><strong>{account.nickname || account.uid}</strong><div className="text-dim mono ca-uid">{account.uid}</div>{account.reason && <div className="text-dim">{account.reason}</div>}</td>
              <td><span className={`badge ${account.disabled ? 'badge-danger' : account.cooling ? 'badge-warn' : 'badge-ok'}`}>{account.disabled ? '已禁用' : account.cooling ? '冷却中' : '正常'}</span></td>
              <td>{account.token_remaining}</td><td>{account.active_concurrent} / {account.max_concurrent}</td>
              <td><div className="ios-toolbar">
                <button className="btn btn-sm" title="签到" aria-label={`签到 ${account.uid}`} disabled={!writable || busy} onClick={() => void run('checkin', { uid: account.uid })}><Check size={15} /></button>
                <button className="btn btn-sm" title="刷新 Token" aria-label={`刷新 Token ${account.uid}`} disabled={!writable || busy} onClick={() => void run('keepalive', { uid: account.uid })}><RefreshCw size={15} /></button>
                <button className="btn btn-sm" title={account.disabled ? '启用' : '禁用'} aria-label={`${account.disabled ? '启用' : '禁用'} ${account.uid}`} disabled={busy || (account.disabled ? !unlocked : !writable)} onClick={() => void run(`accounts/${account.disabled ? 'enable' : 'disable'}`, { uid: account.uid })}>{account.disabled ? <Play size={15} /> : <Pause size={15} />}</button>
                {account.cooling && <button className="btn btn-sm" title="清除冷却" disabled={!unlocked || busy} onClick={() => void run('accounts/clear-cooldown', { uid: account.uid })}><KeyRound size={15} /></button>}
                <button className="btn btn-sm btn-danger" title="删除凭证" aria-label={`删除 ${account.uid}`} disabled={!unlocked || busy} onClick={() => setDeleting(account)}><Trash2 size={15} /></button>
              </div></td>
            </tr>)}</tbody>
          </table></div>}
        </section>
        <section className="ios-group"><div className="ios-group-head"><h2>模型</h2></div><div className="ca-models">{overview.models.map((model) => <code key={model.id}>codearts:{model.id}</code>)}</div></section>
      </>}
      {importing && <Modal title="导入 CodeArts 凭证" onClose={() => { if (!busy) setImporting(false) }} footer={<>
        <button className="btn" disabled={busy} onClick={() => setImporting(false)}>取消</button>
        <button className="btn btn-primary" disabled={busy || !rawJSON.trim()} onClick={() => void run('accounts/import', { raw_json: rawJSON })}>{busy ? <Spinner /> : <FileUp size={16} />}导入</button>
      </>}>
        <label htmlFor="ca-json">凭证 JSON</label><textarea id="ca-json" className="mono ca-json" value={rawJSON} onChange={(e) => setRawJSON(e.target.value)} autoComplete="off" spellCheck={false} placeholder='{"user_id":"...","cloud_dragon_token":"...","expiration":"..."}' />
      </Modal>}
      {deleting && <ConfirmDialog title="删除 CodeArts 账号" message={`删除 ${deleting.nickname || deleting.uid} 的本地凭证？`} danger busy={busy} onCancel={() => { if (!busy) setDeleting(null) }} onConfirm={() => void run('accounts/delete', { uid: deleting.uid, confirm: deleting.uid })} />}
    </div>
  )
}
