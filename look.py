import sys,time,subprocess,tempfile,urllib.request
sys.path.insert(0,"tools/uicheck"); import uicheck as u
from playwright.sync_api import sync_playwright
d=tempfile.mkdtemp(); B="http://127.0.0.1:18080"
P=subprocess.Popen(["/tmp/hms","edge","-data",d,"-listen","127.0.0.1:18080","-admin-password","admin-password"],stdout=open("/tmp/h.log","w"),stderr=subprocess.STDOUT); time.sleep(3)
u.seed(B)
V=["home","today","bookings","calendar","rooms","hk","pos","stock","reports","accounts","setup","computer"]
with sync_playwright() as p:
  for sw in("allow","block"):
    b=p.firefox.launch(); hung=0; n=0
    for i in range(25):
      c=b.new_context(viewport={"width":390,"height":800},service_workers=sw); g=c.new_page(); op={}
      g.on("request",lambda r:op.__setitem__(id(r),r.url)); g.on("requestfinished",lambda r:op.pop(id(r),None)); g.on("requestfailed",lambda r:op.pop(id(r),None))
      def go(url,what):
        global hung,n
        n+=1
        try: g.goto(url,timeout=8000); return True
        except Exception as e:
          hung+=1; t=time.time()
          try: urllib.request.urlopen(B+"/",timeout=5).read(); srv="server answers in %.2f"%(time.time()-t)
          except Exception as x: srv="server: "+str(x)
          try: st=g.evaluate("[document.readyState,location.href,performance.getEntriesByType('resource').length,!!navigator.serviceWorker.controller]")
          except Exception as x: st=str(x)[:90]
          print(sw,i,what,"HUNG",st,srv,"open",list(op.values())[:10],flush=True)
          try: g.goto(url,timeout=8000); print("   second try fine",flush=True)
          except Exception: print("   second try hung too",flush=True)
          return False
      if go(B+"/","first") :
        g.fill("input[autocomplete=username]","admin"); g.fill("input[type=password]","admin-password"); g.click("form button"); g.wait_for_timeout(900)
        for v in V: go(B+"/#/"+v,v); g.wait_for_timeout(350)
        try: g.reload(timeout=8000)
        except Exception as e: print(sw,i,"reload HUNG",list(op.values())[:10],flush=True); hung+=1
      c.close()
    print(sw,"hung",hung,"of",n,flush=True); b.close()
P.terminate()
