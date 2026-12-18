# Original flat drawings for ghms.ng. Run: python3 art.py OUTDIR
import math,random,sys,os
out=sys.argv[1]; os.makedirs(out,exist_ok=True)
r1=lambda x:('%.1f'%x).rstrip('0').rstrip('.')
def palm_symbol(id,seed,col,dark,n=9,L=92):
    R=random.Random(seed); P=[];Q=[]
    for i in range(n):
        a=math.radians(-200+ i*(220/(n-1)))+R.uniform(-.07,.07); l=L*R.uniform(.88,1.08)
        ex,ey=math.cos(a)*l,math.sin(a)*l*.72+l*.38*(abs(math.cos(a)))
        cx,cy=math.cos(a)*l*.55,math.sin(a)*l*.9-l*.12
        tgt=P if i%2 else Q; tgt.append(f'M0 0Q{r1(cx)} {r1(cy)} {r1(ex)} {r1(ey)}')
        pts=[]
        for k in range(2,13):
            t=k/12.5; x=2*(1-t)*t*cx+t*t*ex; y=2*(1-t)*t*cy+t*t*ey
            dx=2*(1-t)*cx+2*t*(ex-cx); dy=2*(1-t)*cy+2*t*(ey-cy); d=math.hypot(dx,dy) or 1; dx/=d;dy/=d
            w=l*.25*math.sin(math.pi*min(1,t*.8+.2))
            for s in(1,-1):
                px,py=dx*.75-dy*s*.66, dy*.75+dx*s*.66
                tgt.append(f'M{r1(x)} {r1(y)}l{r1(px*w)} {r1(py*w+w*.18)}')
    return f'<g id="{id}" fill="none" stroke-linecap="round"><path stroke="{dark}" stroke-width="3.4" d="{"".join(P)}"/><path stroke="{col}" stroke-width="3.4" d="{"".join(Q)}"/></g>'
def palm(x,y,h,s,id='p',lean=0,trunk='#7a5c43'):
    tx,ty=x+lean,y-h
    return f'<path d="M{r1(x-5*s)} {y}Q{r1(x+lean*.1-3*s)} {r1(y-h*.5)} {r1(tx-2.6*s)} {r1(ty)}h{r1(5.2*s)}Q{r1(x+lean*.1+5*s)} {r1(y-h*.5)} {r1(x+6*s)} {y}z" fill="{trunk}"/><use href="#{id}" transform="translate({r1(tx)} {r1(ty)}) scale({s})"/>'
def cloud(x,y,s,o=.9): return f'<path transform="translate({x} {y}) scale({s})" opacity="{o}" fill="#fff" d="M0 20a14 14 0 0 1 14-14 22 22 0 0 1 41-5 18 18 0 0 1 27 9 11 11 0 0 1 6 21H8A11 11 0 0 1 0 20z"/>'
def grad(id,*stops,x2=0,y2=1): return f'<linearGradient id="{id}" x2="{x2}" y2="{y2}">'+''.join(f'<stop offset="{o}" stop-color="{c}"/>' for o,c in stops)+'</linearGradient>'
def svg(name,w,h,defs,body):
    s=f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {w} {h}" width="{w}" height="{h}"><defs>{defs}</defs>{body}</svg>'
    open(f'{out}/{name}.svg','w').write(s); print(name,len(s))
def bush(x,y,w,h,c): # a hedge of round tops
    n=max(2,round(w/(h*.9))); st=w/n
    return f'<path fill="{c}" d="M{x} {y}v-{r1(h*.5)}'+''.join(f'a{r1(st/2)} {r1(h*.55)} 0 0 1 {r1(st)} 0' for _ in range(n))+f'v{r1(h*.5)}z"/>'
def windows(x,y,cols,rows,dx,dy,w,h,fill): return f'<path fill="{fill}" d="'+''.join(f'M{x+c*dx} {y+r*dy}h{w}v{h}h-{w}z' for r in range(rows) for c in range(cols))+'"/>'

# ---- the hotel front
G='#2f8f5b';D='#1c6b45'
R=random.Random(4)
defs=grad('s',(0,'#8fb8f2'),(.55,'#cfe0fb'),(1,'#fdeedd'))+grad('w',(0,'#ffffff'),(1,'#e9edf5'))+grad('v',(0,'#dfe6f1'),(1,'#c9d3e3'))+grad('g',(0,'#ffe3a6'),(1,'#ffc766'))+grad('r',(0,'#c7cfdd'),(1,'#aab5c8'))+grad('b',(0,'#2c4f9e'),(1,'#1b3577'))+palm_symbol('p',3,G,D)
b='<path fill="url(#s)" d="M0 0h840v560H0z"/><circle cx="130" cy="150" r="46" fill="#fff6e3"/><circle cx="130" cy="150" r="78" fill="#fff6e3" opacity=".35"/>'
b+=cloud(230,70,1.15)+cloud(40,232,.8,.7)+cloud(560,38,.9,.75)
b+='<path fill="#b9cdea" d="M0 372q70-40 140-18t120-14 130 10v80H0z"/><path fill="#94bda8" d="M0 396q60-26 130-10t150-8v70H0z"/>'
# main block, seen face on, with a side wing
b+='<path fill="url(#v)" d="M232 200h120v232H232z"/><path fill="#fff" d="M224 190h132v12H224z"/>'
for r in range(4):
    for c in range(2):
        x,y=250+c*48,220+r*48; lit=(r*2+c)%3!=1
        b+=f'<path fill="{"url(#g)" if lit else "url(#b)"}" d="M{x} {y}h32v30h-32z"/><path stroke="#fff" stroke-width="2" d="M{x+16} {y}v30"/>'
b+='<path fill="url(#w)" d="M350 84h380v350H350z"/><path fill="#1d4ed8" d="M342 70h396v16H342z"/><path fill="#fff" d="M470 48h140v24H470z"/><path fill="#1d4ed8" d="M486 56h108v7H486z" opacity=".85"/>'
for r in range(4):
    y=112+r*56
    b+=f'<path fill="#dbe3ef" d="M350 {y+44}h380v5H350z"/>'
    for c in range(6):
        x=370+c*58.5; lit=(r*5+c*3)%4!=1
        b+=f'<path fill="{"url(#g)" if lit else "url(#b)"}" d="M{r1(x)} {y}h44v36h-44z"/><path fill="#fff" opacity=".38" d="M{r1(x)} {y}h14l-10 36h-4z"/><path stroke="#f7f9fc" stroke-width="2.5" d="M{r1(x+22)} {y}v36"/>'
        b+=f'<path fill="none" stroke="#51607a" stroke-width="1.6" d="M{r1(x-3)} {y+34}v-11h50v11M{r1(x+6)} {y+34}v-11m8.500 11v-11m8 11v-11m8 11v-11m8 11v-11"/>'
# ground floor: glass, canopy, columns
b+='<path fill="#22345c" d="M350 338h380v96H350z"/><path fill="url(#g)" d="M392 348h296v86H392z"/><path stroke="#22345c" stroke-width="4" fill="none" d="M441 348v86M490 348v86M540 348v86M590 348v86M639 348v86M392 372h296"/><path fill="#fff" opacity=".5" d="M404 376h8v58h-8zM603 376h8v58h-8z"/>'
b+='<path fill="#fff" d="M400 318h280l22 24H378z"/><path fill="#d3dceb" d="M378 342h324v12H378z"/>'
b+='<path fill="#fff3cf" d="'+''.join(f'M{414+i*36} 354h14l5 5h-24z' for i in range(8))+'"/>'
for x in(396,668): b+=f'<path fill="#eef2f9" d="M{x} 354h18v84h-18z"/><path fill="#cbd5e6" d="M{x+12} 354h6v84h-6zM{x-4} 432h26v8h-26z"/>'
# forecourt
b+='<path fill="#d9e0ea" d="M0 434h840v126H0z"/><path fill="url(#r)" d="M150 560q120-92 290-116h200q70 30 80 116z"/><path fill="none" stroke="#eef2f8" stroke-width="5" d="M150 560q120-92 290-116M720 560q-10-86-80-116"/><path fill="#ffe9bd" opacity=".55" d="M440 444h200q30 14 46 38H368q32-24 72-38z"/>'
b+='<path fill="#f4f7fb" d="M420 434h240v7H420z"/>'
b+=bush(0,470,232,44,D)+bush(0,500,200,44,G)+'<path fill="#58ab72" d="M0 492h196q-60 22-96 68H0z"/>'+bush(700,462,140,40,D)+'<path fill="#58ab72" d="M716 458h124v102H742q-4-60-26-102z"/>'+bush(752,500,88,40,G)
for x in(372,690): b+=f'<path fill="#16294f" d="M{x} 438h26l-5 24h-16z"/>'+bush(x-5,440,36,38,'#3aa068')
for x,y in((30,470),(92,486),(152,470),(776,480),(820,492)): b+=f'<circle cx="{x}" cy="{y}" r="5" fill="#f59fb4"/><circle cx="{x+13}" cy="{y+6}" r="4" fill="#fff"/>'
b+=palm(172,494,250,1.25,lean=-14)+palm(70,512,328,1.6,lean=16)+palm(782,500,286,1.45,lean=-18)
svg('hotel',840,560,defs,b)

# ---- places: 480x270
W,H=480,270
def skyline(seed,y,x0,x1,hmin,hmax,cols):
    R=random.Random(seed); x=x0; o=''
    while x<x1:
        w=R.randint(20,38); h=R.randint(hmin,hmax); c=R.choice(cols)
        o+=f'<path fill="{c}" d="M{x} {y}v-{h}h{w}v{h}z"/>'
        if h>38: o+=windows(x+5,y-h+7,max(1,(w-6)//8),max(1,(h-12)//11),8,11,4,6,'#ffffff80')
        x+=w+R.randint(1,7)
    return o
water=lambda y,c,l:f'<path fill="{c}" d="M0 {y}h480v{270-y}H0z"/>'+''.join(f'<path stroke="{l}" stroke-width="2.4" stroke-linecap="round" opacity=".7" d="M{x} {y2}h{w}"/>' for x,y2,w in((30,y+18,46),(190,y+14,30),(330,y+26,60),(90,y+38,34),(250,y+46,50),(410,y+44,40)))
boat=lambda x,y,c:f'<path fill="{c}" d="M{x} {y}h52l-9 12H{x+10}z"/><path fill="#fff" d="M{x+16} {y-11}h20v11H{x+16}z"/>'
# Lagos: the bridge over the lagoon
t=(250,60); cab=''.join(f'M{t[0]-1} {t[1]+6+i*7}L{t[0]-24-i*22} 176M{t[0]+1} {t[1]+6+i*7}L{t[0]+24+i*22} 176' for i in range(9))
svg('lagos',W,H,grad('s',(0,'#7fa9ee'),(.6,'#f3d3de'),(1,'#ffe7cf'))+grad('t',(0,'#fff'),(1,'#dfe6f3')),
 '<path fill="url(#s)" d="M0 0h480v270H0z"/><circle cx="392" cy="70" r="24" fill="#fff3dd"/>'+cloud(40,34,.8)+cloud(310,40,.5,.7)
 +skyline(5,184,0,186,26,70,['#8ba4d4','#6f8cc6','#a3b7de'])+skyline(9,184,330,480,30,104,['#5f7fc0','#4468b3','#87a0d1'])
 +water(184,'#5d93d6','#cfe2fa')+f'<path fill="none" stroke="#fff" stroke-width="1.5" d="{cab}"/><path fill="url(#t)" d="M243 200l5-146h4l5 146z"/><path fill="#f3f6fb" d="M0 174h480v9H0z"/><path fill="#b9c8e2" d="M0 183h480v4H0z"/>'
 +''.join(f'<path fill="#dbe4f2" d="M{x} 187h9v22h-9z"/>' for x in(36,106,176,316,386,456))+boat(92,226,'#1d4ed8')+boat(350,238,'#f59e0b'))
# Abuja: the great rock over the city
svg('abuja',W,H,grad('s',(0,'#8cbcf5'),(1,'#e6f1fd'))+grad('k',(0,'#a9a3a6'),(1,'#7d7b86')),
 '<path fill="url(#s)" d="M0 0h480v270H0z"/>'+cloud(30,28,.75)+cloud(380,46,.6)
 +'<path fill="#a8cbb8" d="M0 172q90-56 190-30t290-18v80H0z"/><path fill="url(#k)" d="M96 196q0-66 34-92 18-40 66-44 52-12 86 18 46 20 50 60 16 26 14 58z"/><path fill="none" stroke="#6d6b78" stroke-width="3" stroke-linecap="round" opacity=".55" d="M152 96q-14 40-10 84M194 70q-10 40-4 112M240 74q-4 46 8 104M286 96q6 36 14 84"/><path fill="none" stroke="#cfcacb" stroke-width="3" stroke-linecap="round" opacity=".7" d="M172 80q-12 40-10 98M216 66q-8 50 2 110"/>'
 +bush(0,204,480,24,'#3d9463')+skyline(12,220,14,110,18,44,['#fff','#eef2f9','#dfe7f4'])+skyline(3,220,350,470,18,58,['#fff','#e6ecf6','#f6f8fc'])
 +'<path fill="#fff" d="M186 220v-30h108v30z"/><path fill="#e7b73b" d="M206 190a34 32 0 0 1 68 0z"/><path fill="#e7b73b" d="M238 150h4v12h-4z"/>'+''.join(f'<path fill="#fff" d="M{x} 220v-78l4-10 4 10v78z"/><path fill="#e7b73b" d="M{x+1} 141l3-9 3 9z"/>' for x in(170,302))+windows(194,198,5,1,20,0,9,16,'#9db6dd')
 +'<path fill="#58ab72" d="M0 220h480v50H0z"/><path fill="#c3ccda" d="M196 270l34-50h20l34 50z"/><path stroke="#fff" stroke-width="3" stroke-dasharray="7 7" d="M240 222v48"/>'+bush(0,252,170,26,'#2f8f5b')+bush(310,252,170,26,'#2f8f5b'))
P=palm_symbol('p',3,G,D,n=8,L=80)
# the creeks and rivers of the south
svg('river',W,H,grad('s',(0,'#86c5f1'),(1,'#f4f3df'))+P,
 '<path fill="url(#s)" d="M0 0h480v270H0z"/><circle cx="96" cy="62" r="22" fill="#fff4d2"/>'+cloud(210,30,.8)+cloud(370,62,.55,.8)
 +bush(0,160,480,34,'#7fb997')+bush(0,168,200,40,'#3d9463')+bush(300,168,180,44,'#3d9463')+water(164,'#63a7c9','#dceff6')
 +''.join(f'<path fill="{c}" d="M{x} 138h44v24H{x}z"/><path fill="#b5533c" d="M{x-5} 138l27-17 27 17z"/><path fill="#20335c" d="M{x+8} 146h9v10h-9zM{x+27} 146h9v10h-9z"/>' for x,c in((214,'#fff'),(268,'#ffe9bd')))
 +palm(40,172,96,.72,lean=-8)+palm(96,174,122,.84,lean=10)+palm(424,172,118,.86,lean=-10)+palm(464,176,84,.66,lean=8)
 +'<path fill="#7a4a2d" d="M150 214q66 20 140 0l-12 16q-60 9-116 0z"/><path stroke="#7a4a2d" stroke-width="3" d="M252 176l-24 46"/><circle cx="240" cy="184" r="7" fill="#5b3a28"/><path fill="#1d4ed8" d="M232 192h17l3 24h-23z"/>'+boat(362,222,'#1d4ed8'))
# the Atlantic beach
svg('beach',W,H,grad('s',(0,'#6fb4f4'),(1,'#dff1fd'))+grad('e',(0,'#2f86d1'),(1,'#62c1dc'))+P,
 '<path fill="url(#s)" d="M0 0h480v270H0z"/>'+cloud(60,36,.8)+cloud(250,24,.6,.8)
 +skyline(21,136,300,480,28,74,['#fff','#e9eff9','#d5e0f2'])+bush(290,142,190,18,'#3d9463')+'<path fill="url(#e)" d="M0 132h300q60 4 180 8v130H0z"/><path fill="#fff" opacity=".85" d="M480 162q-120 2-200 26t-128 82h-16q46-62 120-88t224-30z"/><path fill="#f6dfb0" d="M480 170q-124 2-200 28t-120 72h320z"/><path stroke="#dcecfa" stroke-width="2.4" stroke-linecap="round" d="M40 158h44M150 150h30M60 188h60M24 222h50M190 172h40"/>'
 +'<path fill="#1d4ed8" d="M300 214a32 22 0 0 1 64 0z"/><path fill="#fff" d="M321 214a11 22 0 0 1 22 0z"/><path stroke="#7a5c43" stroke-width="3" d="M332 194v46"/><path fill="#fff" d="M344 236h40l8-10h6l-8 16h-46z"/>'+palm(432,250,150,1.05,lean=-22)+palm(464,258,104,.8,lean=6))
# hills and red roofs: Ibadan, Enugu, Jos, Benin
roofs=''; R=random.Random(8)
for row,y in enumerate((176,204,234)):
    x=-10+row*9
    while x<480:
        w=R.randint(34,52); c=R.choice(['#fff','#fff3dc','#eef2f9','#f9e6d2']); rc=R.choice(['#b5533c','#c8663f','#9c4a3a','#a85a45'])
        roofs+=f'<path fill="{c}" d="M{x} {y}h{w}v40h-{w}z"/><path fill="{rc}" d="M{x-5} {y}l9-14h{w-8}l9 14z"/><path fill="#3b5288" d="M{x+7} {y+8}h8v9h-8zM{x+w-16} {y+8}h8v9h-8z"/>'; x+=w+R.randint(8,16)
svg('hills',W,H,grad('s',(0,'#8fc0f3'),(1,'#fbeeda')),
 '<path fill="url(#s)" d="M0 0h480v270H0z"/><circle cx="384" cy="64" r="24" fill="#fff4d2"/>'+cloud(60,36,.8)+cloud(250,52,.55,.8)
 +'<path fill="#a9c8d9" d="M0 150Q70 70 150 116T300 84t180 48v60H0z"/><path fill="#79b08d" d="M0 166q80-50 170-22t310-16v70H0z"/>'+bush(0,172,480,22,'#3d9463')+roofs+bush(60,268,70,30,G)+bush(250,270,90,34,G)+bush(400,268,80,28,G))
# the north: a city gate under a wide sky
svg('gate',W,H,grad('s',(0,'#84b9f2'),(1,'#fde6c2'))+grad('m',(0,'#e0a873'),(1,'#c98a55'))+P,
 '<path fill="url(#s)" d="M0 0h480v270H0z"/><circle cx="104" cy="70" r="26" fill="#fff2cf"/>'+cloud(290,32,.8)+cloud(180,60,.5,.8)
 +'<path fill="#e9c596" d="M0 178q120-24 240-8t240-10v60H0z"/>'+skyline(31,196,0,120,16,36,['#eec998','#e3b684','#f5d9b0'])+skyline(35,196,360,480,16,40,['#eec998','#e3b684','#f5d9b0'])
 +'<path fill="url(#m)" d="M112 214v-66h256v66z"/><path fill="url(#m)" d="M146 214l8-128h44l6 128zM276 214l6-128h44l8 128z"/><path fill="url(#m)" d="M196 108h88v60h-88z"/><path fill="#e0a873" d="'+''.join(f'M{x} {y}l6-14 6 14z' for x,y in((154,88),(170,88),(186,88),(282,88),(298,88),(314,88),(204,110),(222,110),(240,110),(258,110),(112,150),(128,150),(340,150),(354,150)))+'"/><path fill="#5d3a20" d="M214 214v-44a26 26 0 0 1 52 0v44z"/><path fill="none" stroke="#fbe6c8" stroke-width="3" d="M207 214v-44a33 33 0 0 1 66 0v44M164 110l12-10 12 10-12 10zM292 110l12-10 12 10-12 10zM164 146l12-10 12 10-12 10zM292 146l12-10 12 10-12 10z"/>'
 +'<path fill="#e2b882" d="M0 212h480v58H0z"/><path fill="#f3d7ab" d="M186 270l32-56h44l32 56z"/>'+palm(54,232,112,.82,lean=8)+palm(430,236,128,.9,lean=-12)+bush(0,248,80,24,'#58ab72')+bush(404,252,76,26,'#58ab72'))
