import { execFileSync, spawn, type ChildProcess } from 'node:child_process'
import { randomBytes } from 'node:crypto'
import { mkdtempSync, unlinkSync, rmdirSync, existsSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { tmpdir } from 'node:os'
import { once } from 'node:events'
import { setTimeout as delay } from 'node:timers/promises'
import { get } from 'node:http'
import { createServer } from 'node:net'
import { test } from '@playwright/test'
import { runtime, runtimePort as port } from './ports'
// Each readiness probe uses a fresh local socket, including after a forced restart.
function ready() {
  return new Promise<boolean>((resolve) => {
    const probe = get(
      {
        hostname: '127.0.0.1',
        port,
        path: '/health/ready',
        agent: false,
        signal: AbortSignal.timeout(1000),
      },
      (res) => {
        res.resume()
        resolve(res.statusCode === 200)
      },
    )
    probe.on('error', () => resolve(false))
  })
}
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
  private worker?: ChildProcess
  private workerBin = ''
  readonly second = randomBytes(32).toString('hex')
  private workers = [randomBytes(32).toString('hex'), randomBytes(32).toString('hex')]
  readonly workerIDs = [
    'worker-0-' + randomBytes(5).toString('hex'),
    'worker-1-' + randomBytes(5).toString('hex'),
  ] as const
  readonly token = randomBytes(32).toString('hex')
  readonly operatorRead = randomBytes(32).toString('hex')
  readonly observer = randomBytes(32).toString('hex')
  readonly workersOnly = randomBytes(32).toString('hex')
  readonly operatorDrain = randomBytes(32).toString('hex')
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
    this.workerBin = join(this.dir, process.platform === 'win32' ? 'worker.exe' : 'worker')
    execFileSync('go', ['build', '-o', this.workerBin, './cmd/agentscope-worker'], {
      ...common,
      cwd: resolve('..'),
      env: { ...process.env, GOWORK: 'off', CONSOLE_E2E_DSN: '' },
    })
    this.env = {
      SystemRoot: process.env.SystemRoot,
      PATH: process.env.PATH,
      AGENTSCOPE_RUNTIME_DSN: dsn,
      AGENTSCOPE_RECORDING_READ_DSN: dsn,
      AGENTSCOPE_RUNTIME_TOKENS: JSON.stringify({
        [this.token]: 'owner-' + randomBytes(6).toString('hex'),
        [this.second]: 'other-' + randomBytes(6).toString('hex'),
      }),
      AGENTSCOPE_WORKER_TOKENS: JSON.stringify(
        Object.fromEntries(this.workers.map((token, i) => [token, this.workerIDs[i]])),
      ),
      AGENTSCOPE_OPERATOR_TOKENS: JSON.stringify({
        [this.observer]: { operator_id: 'obs-only', permissions: ['observability:read'] },
        [this.workersOnly]: { operator_id: 'workers-only', permissions: ['workers:read'] },
        [this.operatorRead]: {
          operator_id: 'e2e-viewer',
          permissions: ['workers:read', 'observability:read'],
        },
        [this.operatorDrain]: {
          operator_id: 'e2e-admin',
          permissions: ['workers:read', 'workers:drain', 'observability:read'],
        },
      }),
    }
    this.stage = 'migration'
    execFileSync(this.bin, ['-migrate'], { ...common, cwd: this.dir, env: this.env })
    execFileSync(this.workerBin, ['-migrate'], { ...common, cwd: this.dir, env: this.workerEnv(0) })
    await this.start()
  }
  async start() {
    this.stage = 'readiness'
    await freePort()
    this.child = spawn(this.bin, ['-listen', '127.0.0.1:' + port], {
      windowsHide: true,
      cwd: this.dir,
      stdio: ['ignore', 'ignore', 'pipe'],
      env: this.env,
    })
    // Only report allow-listed causes. Runtime logs can contain credentials and identifiers.
    let cause = 'unknown'
    this.child.stderr?.on('data', (data: Buffer) => {
      const message = data.toString()
      if (/listen tcp|bind:/.test(message)) cause = 'listen'
      if (/database unavailable/.test(message)) cause = 'database'
      if (/invalid|requires a JSON/.test(message)) cause = 'configuration'
    })
    const deadline = Date.now() + 25000
    while (Date.now() < deadline && this.child.exitCode === null) {
      if (await ready()) {
        this.stage = 'browser'
        return
      }
      await delay(180)
    }
    this.stage =
      this.child.exitCode === null ? 'readiness timeout' : 'runtime exited before readiness'
    this.stage += ' cause=' + cause + ' exit=' + this.child.exitCode
    test.info().annotations.push({ type: 'phase', description: this.stage })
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
  private workerEnv(index: number) {
    return {
      SystemRoot: process.env.SystemRoot,
      PATH: process.env.PATH,
      AGENTSCOPE_RECORDING_DSN: this.env.AGENTSCOPE_RUNTIME_DSN,
      AGENTSCOPE_WORKER_TOKEN: this.workers[index],
    }
  }
  launch(index: number) {
    this.worker = spawn(this.workerBin, ['-runtime', runtime, '-concurrency', '2'], {
      cwd: this.dir,
      env: this.workerEnv(index),
      windowsHide: true,
      stdio: 'ignore',
    })
  }
  async killWorker() {
    const p = this.worker
    if (p && p.exitCode === null && p.signalCode === null) {
      const done = once(p, 'exit')
      p.kill('SIGKILL')
      await done
    }
    this.worker = undefined
  }
  async dispose() {
    await this.killWorker()
    if (this.workerBin && existsSync(this.workerBin)) unlinkSync(this.workerBin)
    await this.stop()
    if (this.bin && existsSync(this.bin)) unlinkSync(this.bin)
    if (this.dir) rmdirSync(this.dir)
  }
}
