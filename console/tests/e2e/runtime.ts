import { execFileSync, spawn, type ChildProcess } from 'node:child_process'
import { randomBytes } from 'node:crypto'
import { mkdtempSync, unlinkSync, rmdirSync, existsSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { tmpdir } from 'node:os'
import { once } from 'node:events'
import { setTimeout as delay } from 'node:timers/promises'
import { createServer } from 'node:net'
const port = 8080
async function freePort() {
  const server = createServer()
  server.listen(port, '127.0.0.1')
  await once(server, 'listening')
  await new Promise<void>((done) => server.close(() => done()))
}
export class TestRuntime {
  private child?: ChildProcess
  private dir = ''
  private bin = ''
  private env: NodeJS.ProcessEnv = {}
  readonly token = randomBytes(32).toString('hex')
  // Report only the stage, never child process output or connection parameters.
  stage = 'configuration'
  async prepare() {
    const dsn = process.env.CONSOLE_E2E_DSN
    if (!dsn) throw Error('A dedicated CONSOLE_E2E_DSN is required')
    await freePort()
    this.dir = mkdtempSync(join(tmpdir(), 'agentscope-console-'))
    this.bin = join(this.dir, process.platform === 'win32' ? 'runtime.exe' : 'runtime')
    const common = { stdio: 'ignore' as const, windowsHide: true, timeout: 120000 }
    this.stage = 'build'
    execFileSync('go', ['build', '-o', this.bin, './cmd/agentscope-runtime'], {
      ...common,
      cwd: resolve('..'),
      env: { ...process.env, GOWORK: 'off', CONSOLE_E2E_DSN: '' },
    })
    this.env = {
      SystemRoot: process.env.SystemRoot,
      PATH: process.env.PATH,
      AGENTSCOPE_RUNTIME_DSN: dsn,
      AGENTSCOPE_RUNTIME_TOKENS: JSON.stringify({ [this.token]: 'console-owner' }),
    }
    this.stage = 'migration'
    execFileSync(this.bin, ['-migrate'], { ...common, env: this.env })
    await this.start()
  }
  async start() {
    this.stage = 'readiness'
    await freePort()
    this.child = spawn(this.bin, ['-listen', '127.0.0.1:' + port], {
      windowsHide: true,
      stdio: 'ignore',
      env: this.env,
    })
    const deadline = Date.now() + 25000
    while (Date.now() < deadline && this.child.exitCode === null) {
      const res = await fetch('http://127.0.0.1:8080/health/ready', {
        signal: AbortSignal.timeout(1000),
      }).catch(() => null)
      if (res?.status === 200) {
        this.stage = 'browser'
        return
      }
      await delay(180)
    }
    throw Error('Runtime readiness failed')
  }
  async stop() {
    const child = this.child
    if (child && child.exitCode === null && child.signalCode === null) {
      const exit = once(child, 'exit')
      child.kill()
      const timer = setTimeout(() => child.kill('SIGKILL'), 6000)
      try {
        await exit
      } finally {
        clearTimeout(timer)
      }
    }
    this.child = undefined
  }
  async dispose() {
    await this.stop()
    if (this.bin && existsSync(this.bin)) unlinkSync(this.bin)
    if (this.dir) rmdirSync(this.dir)
  }
}
