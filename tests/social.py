"""Social API checks against a disposable local Compose instance."""
import secrets
from identity import send

def account(slot):
    login=dict(nick='P'+secrets.token_hex(5),password=secrets.token_hex(12))
    session=dict(device=device,slot=slot)
    token=send("register",session|login)["token"]
    return login['nick'],session|dict(token=token),send('login',login)['cookie']

device=secrets.token_hex(32)
a,A,webA=account(0)
b,B,webB=account(1)
c,C,_=account(2)
def call(who,action,nick='',text='',cursor=0,status=200):
    body=dict(action=action,nick=nick,text=text,cursor=cursor)
    if isinstance(who,str):return send('social',body,status,who)
    return send('social',who|body,status)
def profile(who,peer):
    return call(who,'profile',peer)['items'][0]

call(A,'avatar',text='ab'*72)
call(A,'play',text='snake')
assert profile(B,a)==dict(nick=a,state='none',avatar='ab'*72)
call(B,'history',a,status=401)
call(B,'send',a,'no',status=401)
call(B,'contacts',a,status=401)
call(A,'request',b)
assert profile(B,a)['state']=='incoming'
call(A,'accept',b,status=401)
call(A,'cancel',b)
call(A,'request',b)
call(B,'reject',a)
call(webB,'request',a.lower())
call(A,'accept',b)
assert profile(B,a)['game']=='snake'
assert call(webB,'activity',a)['items'][0]['game']=='snake'
assert call(webB,'contacts',a)['items'][0]['nick']==b
java_game='java-78db176235bd6f73'
send('sync?java=1',A|dict(action='home',games={java_game:0},titles={java_game:'Bounce'}))
call(A,'play',text=java_game)
send('sync?java=1',A|dict(action='home',games={}))
played=call(webB,'activity',a)['items'][0]
assert played['game']==java_game and played['title']=='Bounce'
call(A,'status',text='invisible')
assert profile(B,a)['status']=='offline' and 'game' not in profile(B,a)
call(A,'status',text='online')
for i in range(6):call(webA,'send',b,f'Привіт 👋 {i}')
call(A,'invite',b,'snake')
first=call(B,'history',a)
assert first['items'][0]['game']=='snake' and first['unread']==7
second=call(B,'history',a,cursor=first['next'])
assert len(second['items'])==3 and second['items'][-1]['text']=='Привіт 👋 0'
call(B,'read',a,cursor=first['items'][0]['id'])
assert not call(webB,'contacts').get('unread')
call(B,'send',a,'👍')
assert call(webA,'contacts')['items'][0]['unread']==1
call(A|dict(slot=1),'history',b,status=401)
call(C,'history',a,status=401)
call(webA,'report',b,'Spam')
call(webA,'block',b)
call(B,'request',a,status=401)
call(B,'history',a,status=401)
call(A,'send',b,'blocked',status=401)
assert profile(A,b)['state']=='blocked'
call(A,'unblock',b)
assert profile(B,a)['state']=='none'
call(B,'request',a)
call(A,'accept',b)
call(B,'remove',a)
call(A,'invite',b,'snake',status=401)
print('ok   contacts, privacy, presence, invitations, web/console history, unread, slot isolation, report and block')
# The launcher polls on behalf of the active slot only.
call(A,'request',b)
call(B,'accept',a)
call(webB,'send',a,'Hello again')
home=dict(games={},firmware='test',free=100,action='home')
assert send('sync?java=1',A|home)['unread']==1
assert not send('sync?java=1',C|home).get('unread')
call(A,'send',b,'a'*145,status=401)
call(A,'avatar',text='x'*144,status=401)
call(A,'status',text='invisible')
call(A,'play',text='private')
assert all(i['game']!='private' for i in call(B,'activity',a)['items'])
assert profile(B,a)['status']=='offline'
print('ok   per-slot badge, text and avatar limits, invisible launches')
