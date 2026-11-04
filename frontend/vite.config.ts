import {defineConfig} from 'vite';
import vue from '@vitejs/plugin-vue';
import ts from 'typescript';
import {fileURLToPath} from 'node:url';
import {readFileSync} from 'node:fs';
import type {ClientRequest, IncomingMessage} from 'node:http';

const devTarget = new URL(process.env.JEEGO_DEV_URL || 'https://localhost:81');

// Keep this a classic standalone script so preferences apply before CSS.
const compileTheme = () => ts.transpileModule(readFileSync(new URL('./src/theme.ts', import.meta.url), 'utf8'), {
  compilerOptions: {target: ts.ScriptTarget.ES2023, module: ts.ModuleKind.None}
}).outputText;

export default defineConfig(({command}) => ({
  plugins: [
    vue({template: {transformAssetUrls: {includeAbsolute: false}}}),
    {
      name: 'jeego-embedded-index',
      configureServer(server) {
        server.middlewares.use((req, res, next) => {
          if (req.url?.split('?')[0] !== '/theme.js') {next(); return;}
          res.setHeader('Content-Type', 'text/javascript');
          res.setHeader('Cache-Control', 'no-store');
          res.end(compileTheme());
        });
      },
      generateBundle(_options, bundle) {
        const source = readFileSync(new URL('./index.html', import.meta.url), 'utf8')
          .replace('<script type="module" src="/src/main.ts"></script>', '<script src="/app.js" defer></script>');
        this.emitFile({type: 'asset', fileName: 'index.html', source});
        // Theme preferences still run before CSS, independently of Vue/session.
        const theme = compileTheme();
        this.emitFile({type: 'asset', fileName: 'theme.js', source: theme});
        const license = readFileSync(new URL('./node_modules/vue/LICENSE', import.meta.url), 'utf8');
        for (const output of Object.values(bundle)) {
          if (output.type === 'chunk' && output.isEntry) output.code = '/*! Vue 3.5.44\n' + license + '\n*/\n' + output.code;
        }
      }
    }
  ],
  // One local bundle keeps the Go asset allowlist narrow and works offline.
  publicDir: false,
  build: {
    outDir: '../internal/web/static',
    emptyOutDir: false,
    cssCodeSplit: false,
    sourcemap: false,
    lib: {
      entry: fileURLToPath(new URL('./src/main.ts', import.meta.url)),
      formats: ['iife'],
      name: 'JeegoUI',
      fileName: () => 'app.js',
      cssFileName: 'style'
    }
  },
  server: {
    proxy: Object.fromEntries(['/api', '/tls', '^/(theme\\.js|xterm[^/]*|jeedom-(logo|symbol)\\.png)$'].map(path => [path, {
      target: devTarget.origin, secure: false, changeOrigin: true, ws: path === '/api',
      // Local development only: preserve the production server's same-origin
      // validation across Vite's loopback HTTPS proxy, including console upgrades.
      configure(proxy) {
        const origin = (outgoing: ClientRequest, incoming: IncomingMessage) => {if (incoming.headers.origin) outgoing.setHeader('Origin', devTarget.origin);};
        proxy.on('proxyReq', origin);
        proxy.on('proxyReqWs', origin);
      }
    }]))
  },
  define: {
    'process.env.NODE_ENV': JSON.stringify(command === 'serve' ? 'development' : 'production'),
    __VUE_OPTIONS_API__: false,
    __VUE_PROD_DEVTOOLS__: false,
    __VUE_PROD_HYDRATION_MISMATCH_DETAILS__: false
  }
}));
