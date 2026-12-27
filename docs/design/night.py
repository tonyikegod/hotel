# The home page's hotel at night (T150), made from the day drawing so the two
# stay the same building. Run: python3 night.py ../../internal/cloud/platform_web/images
import re,sys
d=sys.argv[1]; s=open(f'{d}/hotel.svg').read()
# no sky, sun, clouds or hills: the page's own night is behind it
i=s.index('</defs>')+7; j=s.index('<path fill="url(#v)"')
defs,body=s[:i],s[j:]
swap={ # day -> night; the lit windows stay as they are
 '#ffffff':'#41598f','#e9edf5':'#2b4075','#dfe6f1':'#2f4478','#c9d3e3':'#1f3160', # walls
 '#c7cfdd':'#22345f','#aab5c8':'#15244a','#2c4f9e':'#1a2d5c','#1b3577':'#111f45', # drive, dark windows
 '#1c6b45':'#0f3d3a','#2f8f5b':'#1b5a4c','#3aa068':'#1b5a4c','#58ab72':'#143f42','#7a5c43':'#3a3346', # planting
 '#f7f9fc':'#8a6a35','#51607a':'#0f1b3a','#dbe3ef':'#5a72a8','#22345c':'#0c1631','#16294f':'#0a1430',
 '#eef2f9':'#3a5186','#cbd5e6':'#2a3e70','#d3dceb':'#33497e','#d9e0ea':'#1c2c57','#eef2f8':'#33497e','#f4f7fb':'#3a5186',
 '#f59fb4':'#7d5a7c','#1d4ed8':'#3b6cf0','#ffe9bd':'#ffd98a','#fff3cf':'#fff1c4'}
swap_re=re.compile('|'.join(map(re.escape,swap)))
defs=re.sub(r'<linearGradient id="s".*?</linearGradient>','',defs)
body=body.replace('fill="#fff" opacity=".38"','fill="#fff" opacity=".12"').replace('fill="#fff"','fill="#5f78b0"').replace('stroke="#fff"','stroke="#8a6a35"')
body=body.replace('fill="#5f78b0" opacity=".12"','fill="#fff" opacity=".12"')
R=lambda t:swap_re.sub(lambda m:swap[m[0]],t)
glow='<radialGradient id="l"><stop offset="0" stop-color="#ffc766" stop-opacity=".5"/><stop offset="1" stop-color="#ffc766" stop-opacity="0"/></radialGradient>'
out=R(defs).replace('</defs>',glow+'</defs>')+R(body).replace('</svg>','<ellipse cx="540" cy="452" rx="250" ry="74" fill="url(#l)"/></svg>')
open(f'{d}/hotel-night.svg','w').write(out); print(len(out))
