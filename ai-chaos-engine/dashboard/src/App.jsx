import { useCallback, useEffect, useRef, useState } from 'react'

const ADMIN = import.meta.env.VITE_ADMIN_URL || 'http://localhost:8081'
const PROXY = import.meta.env.VITE_PROXY_URL || 'http://localhost:8080'

const EMPTY = {
  byte_sabotage: { enabled: false, mode: 'strip_brackets', probability: 1 },
  time_warp: { enabled: false, delay_ms: 15000, after_tokens: 1, repeat: false },
  rate_limit: { enabled: false, probability: 1, retry_after: 45, randomize: true },
}

function Toggle({ on, onChange, label }) {
  return (
    <button role="switch" aria-checked={on} aria-label={label} className={'toggle' + (on ? ' on' : '')} onClick={() => onChange(!on)}>
      <span />
    </button>
  )
}

function Field({ label, children }) {
  return (
    <label className="field">
      <span>{label}</span>
      {children}
    </label>
  )
}

function Fault({ id, title, blurb, tone, on, onToggle, children }) {
  return (
    <section className={`fault ${tone}` + (on ? ' active' : '')} aria-labelledby={id}>
      <header>
        <div>
          <h3 id={id}>{title}</h3>
          <p>{blurb}</p>
        </div>
        <Toggle on={on} onChange={onToggle} label={`Turn ${title} ${on ? 'off' : 'on'}`} />
      </header>
      <div className="controls">{children}</div>
    </section>
  )
}

export default function App() {
  const [rules, setRules] = useState(EMPTY)
  const [stats, setStats] = useState(null)
  const [events, setEvents] = useState([])
  const [online, setOnline] = useState(true)
  const [lastWrite, setLastWrite] = useState(null)
  const loaded = useRef(false)

  const load = useCallback(async () => {
    try {
      const r = await fetch(ADMIN + '/api/rules')
      setRules(await r.json())
      loaded.current = true
      setOnline(true)
    } catch { setOnline(false) }
  }, [])

  useEffect(() => { load() }, [load])

  useEffect(() => {
    const tick = async () => {
      try {
        const [s, e] = await Promise.all([fetch(ADMIN + '/api/stats'), fetch(ADMIN + '/api/events')])
        setStats(await s.json()); setEvents(await e.json()); setOnline(true)
        if (!loaded.current) load()
      } catch { setOnline(false) }
    }
    tick()
    const id = setInterval(tick, 1000)
    return () => clearInterval(id)
  }, [load])

  const push = async (next) => {
    setRules(next)
    const t = performance.now()
    try {
      const r = await fetch(ADMIN + '/api/rules', { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(next) })
      setRules(await r.json())
      setLastWrite(Math.round(performance.now() - t))
    } catch { setOnline(false) }
  }
  const patch = (key, p) => push({ ...rules, [key]: { ...rules[key], ...p } })
  const reset = async () => {
    const r = await fetch(ADMIN + '/api/reset', { method: 'POST' })
    setRules(await r.json())
  }

  const { byte_sabotage: bs, time_warp: tw, rate_limit: rl } = rules
  const c = stats?.counters || {}
  const lk = stats?.lookup || {}
  const activeCount = [bs.enabled, tw.enabled, rl.enabled].filter(Boolean).length

  return (
    <div className="app">
      <header className="top">
        <div>
          <h1>AI Chaos Engine</h1>
          <p>Break your LLM calls on purpose, then see whether your app survives.</p>
        </div>
        <div className="status">
          <span className={'dot ' + (online && stats?.redis_ok ? 'ok' : 'bad')} />
          {!online ? 'Proxy offline' : stats?.redis_ok ? 'Redis connected' : 'Redis unreachable'}
          <button className="ghost" onClick={reset}>Reset all</button>
        </div>
      </header>

      <div className="pipeline" aria-label="Request path">
        <div className="node">Your app</div>
        <div className="wire" />
        <div className={'node engine' + (activeCount ? ' hot' : '')}>
          Chaos Engine
          <small>{activeCount ? `${activeCount} fault${activeCount > 1 ? 's' : ''} active` : 'passing traffic untouched'}</small>
        </div>
        <div className="wire" />
        <div className="node">LLM API</div>
        <div className="lookup">
          <b>{lk.p50_us ?? '-'} µs</b>
          <span>median rule lookup in Redis{lk.samples ? ` (p95 ${lk.p95_us} µs, ${lk.samples} samples)` : ''}</span>
          {lastWrite != null && <span>Last toggle applied in {lastWrite} ms, no restart</span>}
        </div>
      </div>

      <div className="faults">
        <Fault id="f1" tone="red" title="Byte-stream sabotage" blurb="Lets the real answer through, then corrupts the stream as it flows back." on={bs.enabled} onToggle={(v) => patch('byte_sabotage', { enabled: v })}>
          <Field label="Damage">
            <select value={bs.mode} onChange={(e) => patch('byte_sabotage', { mode: e.target.value })}>
              <option value="strip_brackets">Strip closing brace</option>
              <option value="garbage">Inject garbage text</option>
              <option value="both">Both</option>
            </select>
          </Field>
          <Field label={`Responses affected: ${Math.round(bs.probability * 100)}%`}>
            <input type="range" min="0" max="1" step="0.05" value={bs.probability} onChange={(e) => patch('byte_sabotage', { probability: +e.target.value })} />
          </Field>
        </Fault>

        <Fault id="f2" tone="amber" title="Time-warp" blurb="Holds back tokens so the stream freezes mid-answer." on={tw.enabled} onToggle={(v) => patch('time_warp', { enabled: v })}>
          <Field label="Stall (seconds)">
            <input type="number" min="0" max="120" value={tw.delay_ms / 1000} onChange={(e) => patch('time_warp', { delay_ms: Math.round(+e.target.value * 1000) })} />
          </Field>
          <Field label="Tokens sent before stall">
            <input type="number" min="0" max="1000" value={tw.after_tokens} onChange={(e) => patch('time_warp', { after_tokens: +e.target.value })} />
          </Field>
          <Field label="Stall on every later token">
            <Toggle on={tw.repeat} onChange={(v) => patch('time_warp', { repeat: v })} label="Repeat stall" />
          </Field>
        </Fault>

        <Fault id="f3" tone="blue" title="Rate-limit mimicry" blurb="Answers with a realistic HTTP 429 and a Retry-After header." on={rl.enabled} onToggle={(v) => patch('rate_limit', { enabled: v })}>
          <Field label="Retry-After (seconds)">
            <input type="number" min="1" max="3600" value={rl.retry_after} onChange={(e) => patch('rate_limit', { retry_after: +e.target.value })} />
          </Field>
          <Field label={`Requests rejected: ${Math.round(rl.probability * 100)}%`}>
            <input type="range" min="0" max="1" step="0.05" value={rl.probability} onChange={(e) => patch('rate_limit', { probability: +e.target.value })} />
          </Field>
          <Field label="Vary Retry-After by up to 15s">
            <Toggle on={rl.randomize} onChange={(v) => patch('rate_limit', { randomize: v })} label="Randomize Retry-After" />
          </Field>
        </Fault>
      </div>

      <div className="stats">
        {[['Requests', c.total], ['Passed clean', c.passed], ['429s sent', c.rate_limited], ['Streams stalled', c.delayed], ['Streams corrupted', c.sabotaged]].map(([k, v]) => (
          <div key={k}><b>{v ?? 0}</b><span>{k}</span></div>
        ))}
      </div>

      <div className="lower">
        <Playground />
        <section className="panel">
          <h2>Live events</h2>
          {events.length === 0 ? (
            <p className="empty">Nothing yet. Turn on a fault, then send a request from the test client.</p>
          ) : (
            <ul className="events">
              {events.map((e, i) => (
                <li key={i}><time>{e.time}</time><span className={'k ' + e.kind}>{e.kind.replace('_', ' ')}</span><em>{e.detail}</em></li>
              ))}
            </ul>
          )}
        </section>
      </div>
    </div>
  )
}

function Playground() {
  const [prompt, setPrompt] = useState('Why do clients need retries?')
  const [timeoutSec, setTimeoutSec] = useState(5)
  const [run, setRun] = useState(null)
  const abortRef = useRef(null)

  const send = async () => {
    const ctrl = new AbortController()
    abortRef.current = ctrl
    let timer
    const arm = () => { clearTimeout(timer); timer = setTimeout(() => ctrl.abort('timeout'), timeoutSec * 1000) }
    const t0 = performance.now()
    const state = { status: 'running', text: '', http: null, chaos: null, retry: null, firstMs: null, totalMs: null, tokens: 0, parseErrors: 0, note: '' }
    const update = (p) => { Object.assign(state, p); setRun({ ...state }) }
    update({})
    arm()
    try {
      const res = await fetch(PROXY + '/v1/chat/completions', {
        method: 'POST', signal: ctrl.signal,
        headers: { 'Content-Type': 'application/json', Authorization: 'Bearer demo' },
        body: JSON.stringify({ model: 'gpt-4o-mini', stream: true, messages: [{ role: 'user', content: prompt }] }),
      })
      update({ http: res.status, chaos: res.headers.get('x-chaos-applied'), retry: res.headers.get('retry-after') })
      if (!res.ok) {
        update({ status: 'rate_limited', totalMs: Math.round(performance.now() - t0), note: await res.text() })
        return
      }
      const reader = res.body.getReader()
      const dec = new TextDecoder()
      let buf = ''
      for (;;) {
        const { done, value } = await reader.read()
        if (done) break
        arm()
        buf += dec.decode(value, { stream: true })
        const lines = buf.split('\n'); buf = lines.pop()
        for (const l of lines) {
          if (!l.startsWith('data:') || l.includes('[DONE]')) continue
          try {
            const piece = JSON.parse(l.slice(5)).choices?.[0]?.delta?.content || ''
            if (state.firstMs == null) state.firstMs = Math.round(performance.now() - t0)
            update({ text: state.text + piece, tokens: state.tokens + 1 })
          } catch { update({ parseErrors: state.parseErrors + 1 }) }
        }
      }
      update({ status: state.parseErrors ? 'broken' : 'healthy', totalMs: Math.round(performance.now() - t0) })
    } catch (e) {
      const timedOut = ctrl.signal.aborted && ctrl.signal.reason === 'timeout'
      update({ status: timedOut ? 'timeout' : 'error', totalMs: Math.round(performance.now() - t0), note: timedOut ? `No data for ${timeoutSec}s, so this client gave up.` : String(e) })
    } finally { clearTimeout(timer) }
  }

  const verdict = {
    healthy: ['ok', 'Stream finished cleanly'],
    rate_limited: ['blue', 'Rejected with 429, a robust client waits and retries'],
    broken: ['red', 'Stream arrived corrupted, a robust client must not crash on bad JSON'],
    timeout: ['amber', 'Client timeout fired, the UI did not freeze'],
    error: ['red', 'Request failed'],
    running: ['idle', 'Waiting for data'],
  }[run?.status || 'running']

  return (
    <section className="panel">
      <h2>Test client</h2>
      <p className="hint">Sends a streaming chat request through the proxy and shows what a real app would see.</p>
      <div className="row">
        <input aria-label="Prompt" value={prompt} onChange={(e) => setPrompt(e.target.value)} />
        <Field label="Give up after silence (s)">
          <input type="number" min="1" max="120" value={timeoutSec} onChange={(e) => setTimeoutSec(+e.target.value)} />
        </Field>
        <button className="primary" onClick={send}>Send request</button>
      </div>
      {run && (
        <div className="result">
          <div className={'verdict ' + verdict[0]}>{verdict[1]}</div>
          <dl>
            <div><dt>HTTP</dt><dd>{run.http ?? '-'}</dd></div>
            <div><dt>Retry-After</dt><dd>{run.retry ?? '-'}</dd></div>
            <div><dt>First token</dt><dd>{run.firstMs != null ? run.firstMs + ' ms' : '-'}</dd></div>
            <div><dt>Total</dt><dd>{run.totalMs != null ? run.totalMs + ' ms' : '...'}</dd></div>
            <div><dt>Parse errors</dt><dd>{run.parseErrors}</dd></div>
            <div><dt>Faults applied</dt><dd>{run.chaos ?? 'none'}</dd></div>
          </dl>
          <pre className="out">{run.text || run.note || '...'}</pre>
        </div>
      )}
    </section>
  )
}
