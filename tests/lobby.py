"""Private, public and resumed rooms on disposable Compose only."""
from concurrent.futures import ThreadPoolExecutor
import secrets
from identity import send

def account():
    user = dict(nick="L"+secrets.token_hex(5), password=secrets.token_hex(12))
    session = dict(device=secrets.token_hex(32), slot=0)
    token = send("register", user | session)["token"]
    return session | dict(token=token), user

match_game = "race-"+secrets.token_hex(5)
def lobby(session, action, code="", expected=200, version=256, game="snake"):
    if action=="quick": game=match_game
    return send("lobby", session | dict(action=action,code=code,version=version,game=game),expected)

a,alice = account()
b,bob = account()
c,_ = account()
d,_ = account()
e,_ = account()
web = send("login",alice)["cookie"]
send("lobby",dict(action="worldCreate",game="pixel-yard",version=256,text="Web"),409,web)
send("lobby",dict(action="create",game="snake",version=256),409,web)
send("sync",a | dict(firmware="0.1.19",games=dict(snake=256)))
send("lobby",dict(action="create",game="snake",version=256),409,web)
room=lobby(a,"create")["lobby"]
code = room["code"]
assert room["host"] and not room["public"]
assert lobby(a,"current")["lobby"] == room
lobby(b,"join",code,409,version=257)
lobby(b,"join",code,409,game="other")
lobby(b,"start",code,409)
send("social",a | dict(action="request",nick=bob["nick"]))
send("social",b | dict(action="accept",nick=alice["nick"]))
invite=dict(action="invite",nick=bob["nick"],text="snake",code=code)
send("social",a | invite)
assert send("social",b | dict(action="history",nick=alice["nick"]))["items"][0]["text"]==code
assert len(lobby(b,"join",code.upper())["items"])==2
lobby(b,"start",code,409)
lobby(a,"start",code,409)
lobby(a,"ticket",code,409)
for p in (a,b): lobby(p,"ready",code)
assert lobby(a,"start",code)["lobby"]["started"]
lobby(c,"join",code,409)
assert lobby(b,"current")["lobby"]["started"]
send("lobby",dict(action="ticket",code=code,game="snake",version=256),409,web)
first = lobby(b,"ticket",code)["ticket"]
assert len(first)==64 and lobby(b,"ticket",code)["ticket"]!=first
lobby(a,"leave",code)
assert "lobby" not in lobby(b,"current")
lobby(c,"join",code,409)
with ThreadPoolExecutor(5) as pool:
    rooms = list(pool.map(lambda p:lobby(p,"quick")["lobby"]["code"],[a,b,c,d,e]))
assert sorted(rooms.count(k) for k in set(rooms)) == [1,4]
for p,k in zip([a,b,c,d,e],rooms): lobby(p,"leave",k,game=match_game)
send("social",a | dict(action="block",nick=bob["nick"]))
code = lobby(a,"quick")["lobby"]["code"]
lobby(b,"join",code,409,game=match_game)
second = lobby(b,"quick")["lobby"]["code"]
assert second!=code
lobby(a,"leave",code,game=match_game)
lobby(b,"leave",second,game=match_game)
print("ok   private invite, version, readiness, resume, ticket, concurrent matchmaking and blocks")

# Advance the expiry of a single generated test room without sleeping 90s.
import subprocess
expired = lobby(c,"create")["lobby"]["code"]
lobby(d,"join",expired)
assert len(expired)==8 and all(ch in "0123456789abcdef" for ch in expired)
subprocess.run(["docker","compose","exec","-T","db","psql","-U","arclet","-d","arclet",
                "-v","ON_ERROR_STOP=1","-c",
                f"UPDATE lobby_members SET expires=now()-interval '1 second' WHERE room='{expired}' AND seat=0"],
               check=True)
assert "lobby" not in lobby(d,"current")
lobby(e,"join",expired,409)
print("ok   host timeout expires room and invite")
