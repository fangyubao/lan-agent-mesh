"""Three real HTTPS nodes and three MCP clients on loopback. No external models."""
from pathlib import Path
import json, os, subprocess, tempfile, socket, time, sys, threading
binary=Path(__file__).resolve().parents[1]/'dist'/('mesh-daemon-windows-amd64.exe' if os.name=='nt' else 'mesh-daemon-linux-amd64')
seats={}
agents=[]
def env(n):
    return {**{k:v for k,v in os.environ.items() if not k.startswith("MESH_")},'MESH_CONFIG':str(root/(n+'.json'))}
def run(n,*args,data='',fail=False):
    p=subprocess.run([binary,*args],env=env(n),input=data.encode(),capture_output=True,timeout=15)
    if (p.returncode!=0)!=fail:raise AssertionError((args,p.returncode,p.stderr.decode(errors='replace')[:300]))
    return p.stdout.decode().strip()
def graph(n):
    return json.loads(run(n,'topology','-json'))['nodes']
def wait(check,seconds=25):
    end=time.monotonic()+seconds
    while time.monotonic()<end:
        try:
            if check():return
        except (AssertionError,IndexError,KeyError):pass
        time.sleep(.3)
    raise AssertionError('condition not reached')
def start(n):
    seats[n]=subprocess.Popen([binary,'daemon'],env=env(n))
    wait(lambda:graph(n)[0]['name']==n)
def stop(n):
    seats[n].terminate();seats[n].wait(timeout=6)
def attach(node,aid,title):
    p=subprocess.Popen([binary,'mcp-flat'],env={**env(node),'MESH_AGENT_ID':aid,'MESH_AGENT_NAME':title},stdin=subprocess.PIPE,stdout=subprocess.PIPE)
    agents.append(p)
    p.stdin.write(json.dumps(dict(jsonrpc='2.0',id=1,method='initialize',params=dict(protocolVersion='2025-06-18',capabilities={},clientInfo=dict(name='test',version='1')))).encode()+b'\n')
    p.stdin.flush()
    # A notification may arrive before the response. Match our JSON-RPC id.
    while True:
        message=json.loads(p.stdout.readline())
        if message.get('id')==1:
            assert 'result' in message, message
            break
        assert 'method' in message and 'id' not in message, message
    p.stdin.write(b'{"jsonrpc":"2.0","method":"notifications/initialized"}\n')
    p.stdin.flush()
def test():
    for n in 'ABC':
        with socket.socket() as s:
            s.bind(('127.0.0.1',0))
            port=s.getsockname()[1]
        run(n,'setup','-ip','127.0.0.1','-port',str(port),'-name',n)
        start(n)
    old=run('A','device','invite')
    code=run('A','device','invite')
    run('B','device','add',data=old,fail=True)
    run('A','device','add',data=code,fail=True)
    run('B','device','add',data=code)
    run('C','device','add',data=code,fail=True)
    run('B','device','add',data=code,fail=True)
    run('C','device','add',data=run('B','device','invite'))
    print('PASS hot pair, invalidated, self, reused and duplicate invitations')
    for aid in ['codex','buddy','qwen']:attach('A',aid,aid.title())
    for aid in ['pi','codex']:attach('C',aid,aid.title())
    attach('B','ops','Ops')
    def all_visible(n):
        nodes=graph(n)
        assert len(nodes)==3 and all(x['online'] for x in nodes)
        assert sum(sum(a['online'] for a in x['agents']) for x in nodes)==6
        assert 'token' not in json.dumps(nodes) and 'certificate' not in json.dumps(nodes)
        return True
    for n in 'ABC':wait(lambda:all_visible(n))
    assert graph('C')[2]['route']=='indirect'
    print(run('C','topology'))
    print('PASS three nodes, six MCP identities, duplicate agent ID on different devices')
    if len(sys.argv)>1:
        out=Path(sys.argv[1]).resolve()
        config=json.loads((root/'A.json').read_text())
        subprocess.run([binary.parent/'MeshDesk.exe','--snapshot',str(out)],env=env('A'),check=True,timeout=25)
        assert out.stat().st_size>5000
    aid=graph('A')[0]['node_id']
    cid=graph('C')[0]['node_id']
    run('A','call','mesh.task.create','-',data=json.dumps(dict(owner_agent_id='codex',target_node_id=cid,target_agent_id='pi',input='not paired')),fail=True)
    stop('B')
    wait(lambda:len(graph('A'))==2 and graph('A')[1]['route']=='offline')
    print('PASS unpaired indirect destination refused, offline expiry')
    start('B')
    wait(lambda:all_visible('A') and all_visible('C'))
    print('PASS restart with persisted pairs')
    run('C','device','add',data=run('A','device','invite'))
    wait(lambda:all(x['route']!='indirect' for x in graph('C')))
    for src in ['codex','buddy','qwen']:
        for dst in ['pi','codex']:
            r=json.loads(run('A','call','mesh.message.send','-',data=json.dumps(dict(peer_id=cid,from_agent_id=src,to_agent_id=dst,body=src+'->'+dst))))
            assert r['message_id']
    for dst in ['pi','codex']:
        messages=json.loads(run('C','call','mesh.message.inbox','-',data=json.dumps(dict(agent_id=dst))))['messages']
        assert {m['body'] for m in messages}=={src+'->'+dst for src in ['codex','buddy','qwen']}
    print('PASS full triangle 3 x 2 addressing')
    from file_checks import check_files
    check_files(aid,cid,root,run,binary,env)
with tempfile.TemporaryDirectory(prefix='mesh-net-') as tmp:
    root=Path(tmp)
    try:test()
    finally:
        for p in agents:
            p.stdin.close()
            try:p.wait(timeout=3)
            except subprocess.TimeoutExpired:p.terminate();p.wait()
        for n,p in seats.items():
            if p.poll() is None:stop(n)
