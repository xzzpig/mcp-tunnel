import { defineConfig } from 'vite'
import { readFileSync } from 'node:fs'
import vue from '@vitejs/plugin-vue'

export default defineConfig({
  plugins: [vue()],
  esbuild: { legalComments: "inline" },
  define: { 'process.env.NODE_ENV': '"production"' },
  build: {
    rollupOptions: {
      output: {
        banner: ['vue', 'yaml']
          .map(
            (name) =>
              '/*! ' +
              name +
              '\n' +
              readFileSync('node_modules/' + name + '/LICENSE', 'utf8').trim() +
              '\n*/',
          )
          .join('\n'),
      },
    },
    target: 'es2022',
    lib: {
      entry: 'src/main.ts',
      name: 'MCPCenter',
      formats: ['iife'],
      fileName: () => 'center.js',
      cssFileName: 'center',
    },
    reportCompressedSize: false,
  },
})
