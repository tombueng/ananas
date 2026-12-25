// Starter server. Replace it with your own application; listen on process.env.PORT.
const http = require('http');
http.createServer((req, res) => {
  res.writeHead(200, { 'Content-Type': 'text/html; charset=utf-8' });
  res.end('<h1>Node site works</h1><p>Edit www/server.js or upload your own application.</p>');
}).listen(process.env.PORT || 8080, '0.0.0.0');
