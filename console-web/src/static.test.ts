import { describe, expect, it } from 'vitest';
import { existsSync, readFileSync, readdirSync, statSync } from 'node:fs';
import { join, resolve } from 'node:path';

// Vitest runs from console-web/; repository root is one level up.
const repoRoot = resolve(process.cwd(), '..');
const read = (relativePath: string) => readFileSync(join(repoRoot, relativePath), 'utf8');

function sourceFiles(dir: string): string[] {
  const files: string[] = [];
  for (const entry of readdirSync(dir)) {
    const full = join(dir, entry);
    if (statSync(full).isDirectory()) {
      files.push(...sourceFiles(full));
    } else if (/\.(ts|tsx)$/.test(entry) && !/\.test\./.test(entry)) {
      files.push(full);
    }
  }
  return files;
}

function serverBlock(nginx: string, serverName: string): string {
  const escaped = serverName.replace(/\./g, '\\.');
  const match = new RegExp(`server\\s*\\{[^}]*server_name\\s+${escaped}\\;[\\s\\S]*?\\n\\}`).exec(nginx);
  return match?.[0] ?? '';
}

describe('standalone console deployment contract', () => {
  it.each(['deploy/web/nginx.conf', 'web/nginx/default.conf'])(
    '%s serves console.agtim.io from the console app and redirects legacy /admin',
    (nginxPath) => {
      const nginx = read(nginxPath);
      const consoleBlock = serverBlock(nginx, 'console.agtim.io');
      expect(consoleBlock).toContain('root /usr/share/nginx/console;');
      expect(consoleBlock).not.toContain('/usr/share/nginx/html');
      expect(consoleBlock).toContain('location ^~ /c/auth/google {');
      expect(consoleBlock).toContain('location ^~ /c/auth/github {');
      expect(consoleBlock).toContain('return 404;');
      const mainBlock = serverBlock(nginx, 'agtim.io _');
      expect(mainBlock).toContain('root /usr/share/nginx/html;');
      expect(mainBlock).toContain('location = /admin {');
      expect(mainBlock).toContain('return 301 https://console.agtim.io/;');
      expect(mainBlock).toContain('location ^~ /admin/ {');
    },
  );

  it('builds console-web into the shared web image', () => {
    expect(read('Dockerfile')).toContain('COPY --from=console-web-builder /src/console-web/dist /usr/share/nginx/console');
    expect(read('deploy/k8s/ci/web.Dockerfile')).toContain('COPY --from=console-build /app/dist/ /usr/share/nginx/console/');
    expect(read('.woodpecker/web.yaml')).toContain('"console-web/**"');
    expect(read('scripts/ci/service-map.yaml')).toContain('console-web/**');
  });

  it('routes console.agtim.io root to the shared web service without OAuth routes', () => {
    const ingress = read('deploy/k8s/ingress-agtim.yaml');
    const consoleIndex = ingress.indexOf('- host: console.agtim.io');
    expect(consoleIndex).toBeGreaterThan(-1);
    const consoleRule = ingress.slice(consoleIndex);
    expect(consoleRule).toContain('path: /');
    expect(consoleRule).toContain('name: web');
    expect(consoleRule).not.toMatch(/oauth|\/auth\/google|\/auth\/github/);
    expect(ingress).not.toMatch(/path: \/admin\/(dashboard|conversations|users|test-accounts)/);
    const apiIngress = read('deploy/k8s/api-host-prod.yaml');
    expect(apiIngress).toContain('console.agtim.io');
    expect(apiIngress).toContain('path: /c/');
    // A bare Prefix /c would also match the main-web SPA routes /chats and
    // /contacts (issue #823).
    expect(apiIngress).not.toMatch(/path: \/c\s*$/m);
  });

  it('removes console.agtim.io from OAuth return origins', () => {
    const oauth = read('deploy/k8s/etc/auth.yaml');
    expect(oauth).not.toContain('console.agtim.io');
  });

  it('reads mail inside the console without any external mail.agtim.io link', () => {
    const files = sourceFiles(join(repoRoot, 'console-web/src'));
    expect(files.length).toBeGreaterThan(0);
    for (const file of files) {
      expect(readFileSync(file, 'utf8'), file).not.toContain('mail.agtim.io');
    }
  });

  it('ships no Google/GitHub/OAuth/passkey login code in console-web', () => {
    const files = sourceFiles(join(repoRoot, 'console-web/src'));
    expect(files.length).toBeGreaterThan(0);
    for (const file of files) {
      const text = readFileSync(file, 'utf8');
      expect(text, file).not.toMatch(/google|github|oauth|passkey|\/auth\/session/i);
      expect(text, file).not.toContain('agents_im.auth.v1');
    }
    const authApi = read('console-web/src/api/auth.ts');
    expect(authApi).toContain('/c/auth/login/email-code');
    expect(authApi).toContain('/c/auth/login/with-email-code');
    expect(authApi).toContain('/c/auth/login/admin-password');
    expect(authApi).not.toContain('/auth/google');
    expect(authApi).not.toContain('/auth/github');
    expect(authApi).not.toContain('/auth/session');
  });

  it('removes the admin console route and admin-only assets from the main web SPA', () => {
    const app = read('web/src/App.tsx');
    expect(app).not.toMatch(/isAdminRoute|AdminConsole|adminOAuthStartHref|console\.agtim\.io/);
    const authApi = read('web/src/api/auth.ts');
    expect(authApi).toContain('/c/auth/');
    expect(authApi).toContain('/start');
    for (const removed of [
      'web/src/pages/AdminConsole.tsx',
      'web/src/pages/AdminConsole.test.tsx',
      'web/src/api/admin.ts',
      'web/src/api/admin.test.ts',
      'web/src/styles/admin.css',
    ]) {
      expect(existsSync(join(repoRoot, removed)), removed).toBe(false);
    }
    expect(read('web/src/styles.css')).not.toContain('admin.css');
    expect(read('web/src/i18n/locales/zh-CN.ts')).not.toMatch(/'admin\.|'auth\.admin\./);
    expect(read('web/src/i18n/locales/en-US.ts')).not.toMatch(/'admin\.|'auth\.admin\./);
  });
});
