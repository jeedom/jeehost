import {defineConfig} from 'vite';
import vue from '@vitejs/plugin-vue';
import {fileURLToPath} from 'node:url';
import {readFileSync} from 'node:fs';

const devTarget = new URL(process.env.JEEGO_DEV_URL || 'https://localhost:81');

export default defineConfig(({command}) => ({
  plugins: [
    vue({template: {transformAssetUrls: {includeAbsolute: false}}}),
    {
      name: 'jeego-embedded-index',
      generateBundle(_options, bundle) {
        const source = readFileSync(new URL('./index.html', import.meta.url), 'utf8')
          .replace('<script type="module" src="/src/main.js"></script>', '<script src="/app.js" defer></script>');
        this.emitFile({type: 'asset', fileName: 'index.html', source});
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
      entry: fileURLToPath(new URL('./src/main.js', import.meta.url)),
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
        const origin = (outgoing, incoming) => {if (incoming.headers.origin) outgoing.setHeader('Origin', devTarget.origin);};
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
