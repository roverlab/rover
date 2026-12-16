/**
 * 仅 Renderer 配置，用于 dev server（多编译器时 dev server 可能无法正确提供 index.html）
 */
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { rspack } from '@rspack/core';
import ReactRefreshRspackPlugin from '@rspack/plugin-react-refresh';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const isDev = process.argv.includes('serve') || process.env.NODE_ENV === 'development';

/** @type {import('@rspack/core').Configuration} */
export default {
  cache: isDev,
  mode: isDev ? 'development' : 'production',
  target: 'web',
  // Tauri 切换 TUN 时需要立即加载配置生成模块，不能等待懒编译的热更新回调。
  lazyCompilation: false,
  experiments: { css: true, cache: isDev ? { type: 'memory' } : false },
  entry: './src/main.tsx',
  output: {
    path: path.join(__dirname, 'dist'),
    filename: '[name].js',
    chunkFilename: '[name].chunk.js',
    publicPath: '/',
    clean: true,
  },
  resolve: {
    alias: { '@': path.resolve(__dirname, '.') },
    extensions: ['.ts', '.tsx', '.js', '.jsx'],
  },
  module: {
    rules: [
      {
        test: /\.tsx?$/,
        use: {
          loader: 'builtin:swc-loader',
          options: {
            jsc: {
              parser: { syntax: 'typescript', tsx: true },
              transform: {
                react: {
                  runtime: 'automatic',
                  development: isDev,
                  refresh: isDev,
                },
              },
            },
          },
        },
      },
      {
        test: /\.css$/,
        use: ['postcss-loader'],
        type: 'css',
      },
    ],
  },
  plugins: [
    new rspack.HtmlRspackPlugin({
      template: './public/index.html',
      title: 'Rover',
      publicPath: '/',
      scriptLoading: 'module',
    }),
    new rspack.CopyRspackPlugin({
      patterns: [{ from: 'public', to: '.', noErrorOnMissing: true, globOptions: { ignore: ['**/index.html'] } }],
    }),
    new rspack.DefinePlugin({
      'process.env.GEMINI_API_KEY': JSON.stringify(process.env.GEMINI_API_KEY),
      'process.env.BASE_URL': JSON.stringify('/'),
      'process.env.NODE_ENV': JSON.stringify(isDev ? 'development' : 'production'),
    }),
    isDev && new ReactRefreshRspackPlugin(),
  ].filter(Boolean),
  devServer: {
    port: 5173,
    hot: process.env.DISABLE_HMR !== 'true',
    client: {
      overlay: false,
    },
  },
  devtool: isDev ? 'eval-cheap-module-source-map' : false,
};
