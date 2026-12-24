import type { Reporter, TestCase, TestResult } from '@playwright/test/reporter'
// Never serialize Playwright call logs, exception strings, DOM snapshots or attachments.
export default class SafeReporter implements Reporter {
  onTestEnd(t: TestCase, result: TestResult) {
    const line = result.error?.location?.line
    const phase = result.annotations.find((a) => a.type === 'phase')
    console.log(result.status, t.title, phase?.description ?? '', line ? 'at line ' + line : '')
  }
  onError() {
    console.error('Browser or test service failed to start. Check the ports and test database.')
  }
}
