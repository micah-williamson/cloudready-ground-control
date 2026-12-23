# A made up model for TestClaudeCode: it answers each request with the next command, and writes down what the last one gave
import http.server, json, os, subprocess, sys, threading
here = os.path.dirname(os.path.abspath(__file__))
commands = json.load(open(here + '/commands.json'))
shell = os.environ.get('TEST_SHELL', 'Bash')

class API(http.server.BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def do_HEAD(self): self.send_response(200); self.end_headers()
    def do_GET(self): self.send_response(404); self.end_headers()
    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers['content-length'])))
        if 'count_tokens' in self.path or 'messages' not in self.path:
            self.send_response(200); self.end_headers(); self.wfile.write(b'{"input_tokens":1}'); return
        results = [c for m in body['messages'] if isinstance(m['content'], list) for c in m['content'] if c['type'] == 'tool_result']
        n = len(results)
        agent = any(t['name'] == shell for t in body.get('tools', []))
        if agent and not results:
            with open(here + '/results.txt', 'a') as f: f.write(f"knows CLAUDE.md: {'TANGERINE' in json.dumps(body)}\n")
        if agent and results:
            with open(here + '/results.txt', 'a') as f: f.write(f"--- {n}: {json.dumps(results[-1]['content'])}\n")
        if agent and n < len(commands):
            block, delta, why = {'type': 'tool_use', 'id': f'toolu_{n}', 'name': shell, 'input': {}}, {'type': 'input_json_delta', 'partial_json': json.dumps({'command': commands[n], 'description': 'x'})}, 'tool_use'
        else:
            block, delta, why = {'type': 'text', 'text': ''}, {'type': 'text_delta', 'text': 'done'}, 'end_turn'
        events = [{'type': 'message_start', 'message': {'id': f'msg_{n}', 'type': 'message', 'role': 'assistant', 'model': body['model'], 'content': [], 'stop_reason': None, 'stop_sequence': None, 'usage': {'input_tokens': 1, 'output_tokens': 1}}},
                  {'type': 'content_block_start', 'index': 0, 'content_block': block}, {'type': 'content_block_delta', 'index': 0, 'delta': delta}, {'type': 'content_block_stop', 'index': 0},
                  {'type': 'message_delta', 'delta': {'stop_reason': why, 'stop_sequence': None}, 'usage': {'output_tokens': 1}}, {'type': 'message_stop'}]
        self.send_response(200); self.send_header('content-type', 'text/event-stream'); self.end_headers()
        for e in events: self.wfile.write(f"event: {e['type']}\ndata: {json.dumps(e)}\n\n".encode())

server = http.server.ThreadingHTTPServer(('127.0.0.1', 8123), API)
threading.Thread(target=server.serve_forever, daemon=True).start()
sys.exit(subprocess.run(sys.argv[1:], stdin=subprocess.DEVNULL).returncode)
