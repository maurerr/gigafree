const { app, net, session } = require('electron');
const http = require('node:http');
const fs = require('node:fs');
const path = require('node:path');

app.setPath('userData', path.join(path.dirname(process.env.GIGAFREE_SIDECAR_SOCKET), 'profile'));
app.commandLine.appendSwitch('disable-gpu');
app.commandLine.appendSwitch('ozone-platform', 'headless');
app.commandLine.appendSwitch('headless');

app.whenReady().then(async () => {
  const ses = session.fromPartition('gigafree-transport');
  const proxy = process.env.GIGAFREE_SIDECAR_PROXY;
  await ses.setProxy(proxy ? { mode: 'fixed_servers', proxyRules: proxy, proxyBypassRules: '<-loopback>' } : { mode: 'direct' });
  const server = http.createServer((incoming, outgoing) => {
    let meta;
    try {
      meta = JSON.parse(Buffer.from(incoming.headers['x-gigafree-metadata'], 'base64').toString());
      const target = new URL(meta.url);
      if (!['http:', 'https:'].includes(target.protocol)) throw new Error('invalid protocol');
    } catch (_) {
      outgoing.writeHead(400).end('invalid request');
      return;
    }
    let request;
    try {
      request = net.request({ method: meta.method, url: meta.url, session: ses, redirect: 'manual' });
      for (const [name, values] of Object.entries(meta.headers)) {
        if (['host', 'connection', 'content-length', 'transfer-encoding', 'sec-fetch-mode'].includes(name.toLowerCase())) continue;
        request.setHeader(name, values.join(', '));
      }
    } catch (_) {
      outgoing.writeHead(502).end('failed to create upstream request');
      return;
    }
    request.on('redirect', () => request.abort());
    request.on('response', response => {
      const headers = { ...response.headers };
      delete headers['transfer-encoding'];
      delete headers['connection'];
      if (['gzip', 'deflate', 'br', 'zstd'].includes(String(headers['content-encoding']).toLowerCase())) {
        delete headers['content-encoding'];
        delete headers['content-length'];
      }
      outgoing.writeHead(response.statusCode, headers);
      response.on('data', chunk => {
        if (!outgoing.write(chunk)) response.pause();
      });
      outgoing.on('drain', () => response.resume());
      response.on('end', () => outgoing.end());
      response.on('error', () => outgoing.destroy());
    });
    request.on('error', err => {
      console.error('Electron upstream error:', err.message);
      if (!outgoing.headersSent) outgoing.writeHead(502).end('Electron upstream request failed');
      else outgoing.destroy();
    });
    incoming.on('data', chunk => {
      if (!request.write(chunk)) incoming.pause();
    });
    request.on('drain', () => incoming.resume());
    incoming.on('end', () => request.end());
    incoming.on('error', () => request.abort());
    outgoing.on('close', () => { if (!outgoing.writableEnded) request.abort(); });
  });
  server.listen(process.env.GIGAFREE_SIDECAR_SOCKET, () => {
    fs.chmodSync(process.env.GIGAFREE_SIDECAR_SOCKET, 0o600);
    console.log('READY');
  });
  process.stdin.resume();
  process.stdin.on('end', () => { server.close(); app.quit(); });
}).catch(err => {
  console.error('Electron sidecar startup failed:', err.message);
  app.exit(1);
});
