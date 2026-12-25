# Starter WSGI application. Replace it with your own (set the entry to module:app).
def app(environ, start_response):
    body = b"<h1>Python site works</h1><p>Edit www/app.py or upload your own application.</p>"
    start_response("200 OK", [("Content-Type", "text/html; charset=utf-8"), ("Content-Length", str(len(body)))])
    return [body]
