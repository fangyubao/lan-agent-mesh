from pathlib import Path
import json,os,sys,subprocess

def check_files(aid,cid,root,run,binary,env):
    def files(n,op,fail=False,**params):
        raw=run(n,'files',data=json.dumps(dict(op=op,**params),ensure_ascii=False),fail=fail)
        if not fail:return json.loads(raw)
    def call(key,**params):
        return json.loads(run('A','call','mesh.chat.'+key,'-',data=json.dumps(params)))
    def start_chat(title):
        return call('start',owner_agent_id='codex',goal=title,participants=[dict(node_id=cid,agent_id='pi')])['thread']['id']
    first=start_chat('接口联调')
    second=start_chat('文档审阅')
    assert {first,second} <= {t['id'] for t in json.loads(run('C','files','threads'))['threads']}
    data=root/"项目资料"
    data.mkdir()
    sub=data/"第一版"
    sub.mkdir()
    (sub/'说明.txt').write_text('测试数据',encoding='utf8')
    (data/'large.txt').write_bytes(b'a'*262145)
    (data/'binary').write_bytes(b'a\x00b')
    a=dict(agent_id='codex',thread_id=first)
    c=dict(agent_id='pi',thread_id=first)
    chat=files('C','add',peer_id=aid,root=str(data),**c)['id']
    assert chat==files('C','add',peer_id=aid,root=str(data),**c)['id']
    shown=files('A','list',node_id=cid,**a)
    assert [i['name'] for i in shown['items']]==[data.name] and str(root) not in str(shown)
    assert not files('A','list',node_id=cid)['items']
    assert not files('A','list',node_id=cid,agent_id='codex',thread_id=second)['items']
    files('A','list',node_id=cid,agent_id='buddy',thread_id=first,fail=True)
    files('A','list',node_id=cid,id=chat,fail=True)
    q=dict(node_id=cid,id=chat,**a)
    assert files('A','list',**q)['items'][0]['name']==sub.name
    assert files('A','read',path='第一版/说明.txt',**q)['content']=='测试数据'
    for path in ('../C.json','/','第一版/../../C.json','binary','large.txt'):
        files('A','read',path=path,fail=True,**q)
    files('C','add',peer_id=aid,root=str(root),fail=True)
    public=root/'交付文档'
    public.mkdir()
    dev=files('C','add',peer_id=aid,root=str(public))['id']
    assert files('A','list',node_id=cid)['items'][0]['id']==dev
    assert not files('B','list',node_id=cid)['items']
    files('B','list',node_id=cid,id=dev,fail=True)
    assert files('C','list',**c)['items'][0]['editable']
    if os.name=='nt' and len(sys.argv)>1:
        snap=Path(sys.argv[1]).resolve().with_name('files.png')
        subprocess.run([binary.parent/'MeshDesk.exe','--files-snapshot',str(snap),cid,'codex',first],env=env('A'),check=True,timeout=35)
        assert snap.stat().st_size>5000
        local=snap.with_name('local-files.png')
        subprocess.run([binary.parent/'MeshDesk.exe','--files-snapshot',str(local)],env=env('C'),check=True,timeout=35)
        assert local.stat().st_size>5000
    call('control',thread_id=first,agent_id='codex',action='pause')
    files('A','list',fail=True,**q)
    call('control',thread_id=first,agent_id='codex',action='resume')
    assert files('A','read',path='第一版/说明.txt',**q)['content']=='测试数据'
    files('C','remove',id=chat)
    files('A','read',path='第一版/说明.txt',fail=True,**q)
    files('C','remove',id=dev)
    assert not files('A','list',node_id=cid)['items'] and (sub/'说明.txt').is_file()
    print('PASS device and chat scopes, participant checks, text preview, path limits, pause and revoke')
