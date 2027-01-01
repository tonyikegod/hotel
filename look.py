import sys,time,subprocess,tempfile,collections
from playwright.sync_api import sync_playwright
d=tempfile.mkdtemp(); B="http://127.0.0.1:18080"
P=subprocess.Popen(["/tmp/hms","edge","-data",d,"-listen","127.0.0.1:18080","-admin-password","admin-password"],stdout=open("/tmp/h.log","w"),stderr=subprocess.STDOUT); time.sleep(3)
with sync_playwright() as p:
  for sw in("allow","block"):
    b=p.firefox.launch(); hung=0; took=[]
    for i in range(40):
      c=b.new_context(viewport={"width":390,"height":800},service_workers=sw); g=c.new_page(); open_={}; log=[]
      g.on("request",lambda r:open_.__setitem__(id(r),r.url)); g.on("requestfinished",lambda r:open_.pop(id(r),None)); g.on("requestfailed",lambda r:(open_.pop(id(r),None),log.append(("failed",r.url,r.failure))))
      g.on("console",lambda m:log.append(m.text)); a=time.time()
      try: g.goto(B+"/",timeout=8000); took.append(time.time()-a)
      except Exception as e:
        hung+=1
        st=[None]
        try: st=g.evaluate("[document.readyState,performance.getEntriesByType('resource').length,!!document.querySelector('input[type=password]')&&document.querySelector('input[type=password]').offsetParent!==null,!!navigator.serviceWorker&&!!navigator.serviceWorker.controller]")
        except Exception as x: st=[str(x)[:80]]
        print(sw,i,"HUNG state",st,"open",list(open_.values())[:12],log[:5],flush=True)
      c.close()
    print(sw,"hung",hung,"of 40; slowest",max(took or [0]),flush=True); b.close()
P.terminate()
