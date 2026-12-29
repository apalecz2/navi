import { execSync } from 'node:child_process'
import { fileURLToPath } from 'node:url'

/** Builds the app into the binary once, so the tests drive what is deployed. */
export default function build() {
  const web = fileURLToPath(new URL('..', import.meta.url))
  if (!process.env.E2E_NO_BUILD) execSync('npm run build', { cwd: web, stdio: 'pipe' })
  execSync('go build -o web/test-results/navi ./cmd/navi', { cwd: web + '..', stdio: 'inherit' })
}
