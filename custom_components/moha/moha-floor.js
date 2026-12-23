// Local, dependency-free renderer. All world coordinates are millimetres in
// the displayed orientation. Room pixels are also the hit-test mask.
(() => {
  const colors = ['#80b8eb','#f6bc8a','#99d4ab','#c6a8e4','#eea6b5','#7bc8c4','#ecd885'];
  const heat = { dirt: {1:'#61cab8',2:'#e65c38'},
    wifi: {10:'#9ba4b4',11:'#ed7258',12:'#f5bc50',13:'#84c99e',14:'#15998d'} };
  const strokes = {no_go_area:'#cf374d',no_mop_area:'#1569aa',virtual_wall:'#cf374d',
    active_zone:'#039874',carpet:'#98641f',path:'#fff'};
  const clamp = (x, a, b) => Math.min(b, Math.max(a, x));
  const distance = (a,b) => Math.hypot(a.x-b.x, a.y-b.y);
  async function unpack(data, size) {
    if (!data) return null;
    if (data instanceof Uint8Array) return data; // Local simulator
    const bytes = Uint8Array.from(atob(data), c => c.charCodeAt(0));
    const stream = new Blob([bytes]).stream().pipeThrough(new DecompressionStream('deflate'));
    const pixels = new Uint8Array(await new Response(stream).arrayBuffer());
    if (pixels.length !== size) throw new Error('Invalid map dimensions');
    return pixels;
  }

  class MohaFloor extends HTMLElement {
    constructor() {
      super();
      const root = this.attachShadow({mode:'open'});
      root.innerHTML = `
        <style>
          :host { display:block; background:var(--secondary-background-color); }
          [hidden] {display:none!important}
          canvas { display:block; width:100%; height:clamp(240px,36vh,430px); touch-action:none; cursor:grab; }
          canvas:active {cursor:grabbing}
          nav, label { display:flex; gap:5px; padding:6px 10px; align-items:center; flex-wrap:wrap; }
          button { color:inherit; background:var(--card-background-color); border:0; border-radius:20px;
            font:inherit; font-size:13px; font-weight:500; cursor:pointer; padding:0 12px; min-height:34px; min-width:34px; }
          button[aria-pressed=true] { color:var(--text-primary-color); background:var(--primary-color); }
          button:disabled { opacity:.45; cursor:default; }
          #layers { margin-inline-end:auto; }
          #options {border-top:1px solid var(--divider-color)}
          label, small { font-size:12px; color:var(--secondary-text-color); }
          input {flex:1; min-width:50px; accent-color:var(--primary-color)}
          small {display:block; text-align:center; padding:4px 12px 8px}
        </style>
        <canvas aria-label="Floor plan. Tap a room to select it, drag to pan, pinch to zoom."></canvas>
        <nav>
          <button id="layers" aria-expanded="false">Layers</button>
          <button id="three" aria-pressed="false">3D</button>
          <button id="turn" hidden aria-label="Turn 3D view">Turn</button>
          <button id="out" aria-label="Zoom out">−</button><button id="fit">Fit</button>
          <button id="in" aria-label="Zoom in">+</button>
        </nav>
        <nav id="options" hidden></nav>
        <small id="heat-legend" hidden></small>
        <small id="position-note" hidden></small>
        <label hidden>Trail <input type="range" min="0" max="100" value="100" aria-label="Trail position"><output>Live</output></label>`;
      this.canvas = root.querySelector('canvas');
      this.ctx = this.canvas.getContext('2d');
      this.base = document.createElement('canvas');
      this.layers = new Set(['Rooms','Carpets','Furniture','Obstacles','Restrictions','Path']);
      this.selected = new Set();
      this.pointers = new Map();
      this.tilt = false;
      this.reset();
      const button = id => root.getElementById(id);
      button('layers').onclick = () => {
        button('options').hidden = !button('options').hidden;
        button('layers').setAttribute('aria-expanded', String(!button('options').hidden));
      };
      button('three').onclick = () => {
        this.tilt = !this.tilt;
        button('three').setAttribute('aria-pressed',String(this.tilt));
        button('turn').hidden = !this.tilt;
        this.reset();
      };
      button('turn').onclick = () => { this.angle += Math.PI/2; this.draw(); };
      button('in').onclick = () => this.zoom(1.35);
      button('out').onclick = () => this.zoom(1/1.35);
      button('fit').onclick = () => this.reset();
      this.toggles = {};
      for (const key of [...this.layers,'Dirt','Wi-Fi']) {
        const toggle = document.createElement('button');
        toggle.textContent = key;
        toggle.onclick = () => {
          if (key === 'Dirt' || key === 'Wi-Fi') {
            const type = key === 'Dirt' ? 'dirt' : 'wifi';
            this.heat = this.heat === type ? null : type;
            this.paint();
          } else if (!this.layers.delete(key)) this.layers.add(key);
          this.syncControls();
          this.draw();
        };
        button('options').append(toggle);
        this.toggles[key] = toggle;
      }
      this.refreshWifi = document.createElement('button');
      this.refreshWifi.textContent = 'Request Wi-Fi map';
      this.refreshWifi.onclick = () => this.dispatchEvent(new Event('wifi-request'));
      button('options').append(this.refreshWifi);
      this.slider = root.querySelector('input');
      this.slider.oninput = () => {
        root.querySelector('output').textContent = this.slider.value === '100' ? 'Live' : this.slider.value+'%';
        this.draw();
      };
      this.gestures();
      this.observer = new ResizeObserver(() => this.draw());
    }

    connectedCallback() { this.observer.observe(this.canvas); }
    disconnectedCallback() {
      this.observer.disconnect();
      this.pointers.clear();
      cancelAnimationFrame(this.animation);
    }

    async load(ha, map) {
      const key = map && [map.entity_id,map.attributes.map_version,map.last_updated].join(':');
      if (key === this.key) return;
      this.key = key;
      if (!map || this.scene?.version !== map.attributes.map_version) {
        this.scene = null;
        this.reset();
      }
      if (!map) return;
      try {
        const scene = await ha.callApi('GET','moha/scene/'+encodeURIComponent(map.entity_id));
        if (key !== this.key) return;
        if (scene.version !== map.attributes.map_version) throw new Error('Map changed');
        const size = scene.width * scene.height;
        const changed = !this.scene || scene.version !== this.scene.version;
        const [cells,dirt,wifi] = await Promise.all([
          changed ? unpack(scene.cells,size) : this.cells, unpack(scene.dirt,size), unpack(scene.wifi,size),
        ]);
        if (key !== this.key) return;
        this.scene = scene;
        this.cells = cells;
        this.data = {dirt,wifi};
        if (this.heat && !this.data[this.heat]) this.heat = null;
        if (changed) {
          this.indexRooms();
          this.slider.value = '100';
          this.position = null;
        }
        this.paths = scene.shapes.filter(([kind]) => kind === 'path').map(([,points]) => points);
        this.length = this.paths.reduce((n, path) => n + path.length, 0);
        if (!this.length) this.slider.value = '100';
        if (this.slider.value === '100') this.shadowRoot.querySelector('output').textContent = 'Live';
        this.syncControls();
        this.paint();
        this.dispatchEvent(new Event('scene-ready'));
        const target = scene.shapes.find(([kind]) => kind === 'robot_position')?.[1][0];
        this.move(target && [...target, scene.heading]);
      } catch (error) {
        if (key !== this.key) return;
        this.scene = null;
        this.dispatchEvent(new Event('scene-ready'));
        console.warn('Moha: using the saved map image instead of the interactive map',error);
      }
    }

    syncControls() {
      for (const [key, toggle] of Object.entries(this.toggles)) {
        const type = key === 'Dirt' ? 'dirt' : key === 'Wi-Fi' ? 'wifi' : null;
        toggle.disabled = !!type && !this.data[type];
        toggle.title = toggle.disabled ? 'No data reported for this map' : '';
        toggle.setAttribute('aria-pressed', String(type ? this.heat === type : this.layers.has(key)));
      }
      this.slider.parentElement.hidden = this.length < 2 || !this.layers.has('Path');
      this.refreshWifi.hidden = !!this.data.wifi;
      const note = this.shadowRoot.getElementById('position-note');
      note.textContent = this.scene.position_source === 'last_known' ? 'Last reported robot position'
        : this.scene.position_source === 'docked' ? 'Robot shown at saved dock location' : '';
      note.hidden = !note.textContent;
      const legend = this.shadowRoot.getElementById('heat-legend');
      legend.hidden = !this.heat;
      legend.textContent = this.heat === 'dirt' ? 'Teal: cleaned · Orange: dirt detected' : 'Gray: unreachable · Red: weak → Green: strong';
    }

    // Choose a label anchor inside each room, even for concave rooms.
    indexRooms() {
      const {width:w, height:h, rooms, grid} = this.scene;
      this.labels = new Map();
      for (const key of Object.keys(rooms)) this.labels.set(+key,{x:0,y:0,n:0,d:Infinity});
      for (let i=0; i<this.cells.length; i++) {
        const a = this.labels.get(this.cells[i]);
        if (a) { a.x += i%w; a.y += Math.floor(i/w); a.n++; }
      }
      for (const a of this.labels.values()) { a.x /= a.n; a.y /= a.n; }
      for (let i=0; i<this.cells.length; i++) {
        const a = this.labels.get(this.cells[i]);
        if (!a) continue;
        const x=i%w, y=Math.floor(i/w), d=(x-a.x)**2+(y-a.y)**2;
        if (d < a.d) { a.d=d; a.point=[(x+.5)*grid,(y+.5)*grid]; }
      }
      this.base.width=w; this.base.height=h;
    }

    select(ids) {
      const tag = [...ids].join(',');
      if (this.tag === tag) return;
      this.tag = tag;
      this.selected = new Set(ids);
      if (this.scene) { this.paint(); this.draw(); }
    }

    paint() {
      const {width,height} = this.scene;
      const ctx = this.base.getContext('2d');
      const pixels = ctx.createImageData(width,height);
      const overlay = this.data[this.heat];
      const palette = {};
      const color = hex => palette[hex] ??= [1,3,5].map(i => parseInt(hex.slice(i,i+2),16));
      const table = Array.from({length:256},(_,id) => color(id === 255 ? '#415268' : id === 254 || overlay ? '#d0dbe5' :
        this.selected.has(String(id)) ? '#30c9b2' : colors[(id+6)%colors.length]));
      for (let i=0; i<this.cells.length; i++) {
        const id=this.cells[i];
        if (!id) continue;
        const hex = id !== 255 && overlay && heat[this.heat][overlay[i]];
        pixels.data.set(hex ? color(hex) : table[id], i*4);
        pixels.data[i*4+3]=255;
      }
      ctx.putImageData(pixels,0,0);
    }

    reset() {
      this.dx=this.dy=0; this.scale=1; this.angle=this.tilt ? -.48 : 0;
      if (this.scene) this.draw();
    }

    zoom(factor,x=0,y=0) {
      const next = clamp(this.scale*factor,1,8);
      this.dx = x - (x-this.dx)*next/this.scale;
      this.dy = y - (y-this.dy)*next/this.scale;
      this.scale=next;
      this.draw();
    }

    gestures() {
      const canvas=this.canvas, points=this.pointers;
      const local = e => {
        const b=canvas.getBoundingClientRect();
        return {x:e.clientX-b.left-b.width/2,y:e.clientY-b.top-b.height/2};
      };
      canvas.onwheel = e => {
        e.preventDefault();
        const p=local(e);
        this.zoom(Math.exp(-e.deltaY*.002),p.x,p.y);
      };
      canvas.onpointerdown = e => {
        if (e.button || points.size>=2) return;
        canvas.setPointerCapture(e.pointerId);
        points.set(e.pointerId, local(e));
        this.tap = points.size === 1 ? local(e) : null;
      };
      canvas.onpointermove = e => {
        const prev=points.get(e.pointerId);
        if (!prev) return;
        const p=local(e);
        if (this.tap && distance(p,this.tap)<5) return;
        this.tap=null;
        const other=[...points.values()].find(a => a!==prev);
        points.set(e.pointerId,p);
        if (other) this.zoom(distance(p,other)/Math.max(1,distance(prev,other)),other.x,other.y);
        else { this.dx+=p.x-prev.x; this.dy+=p.y-prev.y; this.draw(); }
      };
      canvas.onpointerup = e => {
        if (points.has(e.pointerId) && this.tap && this.scene && this.inverse) {
          const {x,y}=local(e);
          const p=this.inverse.transformPoint({x:x+canvas.clientWidth/2,y:y+canvas.clientHeight/2});
          const {width,height,rooms}=this.scene;
          if (p.x>=0 && p.x<width && p.y>=0 && p.y<height) {
            const id=this.cells[Math.floor(p.y)*width+Math.floor(p.x)];
            if (rooms[id]) this.dispatchEvent(new CustomEvent('room-tap',{detail:String(id)}));
          }
        }
        points.delete(e.pointerId);
        this.tap=null;
      };
      canvas.onlostpointercapture=canvas.onpointercancel=e => points.delete(e.pointerId);
    }

    move(target) {
      cancelAnimationFrame(this.animation);
      const start=this.position, at=performance.now();
      this.followTrail = false;
      if (!target || !start || target[2] == null || start[2] == null
        || start.every((n,i) => n === target[i]) || matchMedia('(prefers-reduced-motion: reduce)').matches) {
        this.position=target;
        this.draw();
        return;
      }
      // Animate only the last segment when it ends at the reported robot.
      // Never link independent trace runs across missing frames.
      const last = this.paths.at(-1)?.at(-1);
      const follows = last && Math.hypot(last[0]-target[0],last[1]-target[1]) <= this.scene.grid*2;
      const step = now => {
        const t=clamp((now-at)/850,0,1);
        this.followTrail = follows && t < 1;
        this.position = target.map((n,i) => start[i]+t*(i===2 ? ((n-start[i])%360+540)%360-180 : n-start[i]));
        this.draw();
        if (t<1 && this.isConnected) this.animation=requestAnimationFrame(step);
      };
      this.animation=requestAnimationFrame(step);
    }

    draw() {
      const {canvas,scene,ctx:c}=this;
      if (!scene || !canvas.clientWidth || !canvas.clientHeight) return;
      const w=canvas.clientWidth,h=canvas.clientHeight,dpr=Math.min(devicePixelRatio,2);
      if (canvas.width!==Math.round(w*dpr) || canvas.height!==Math.round(h*dpr)) {
        canvas.width=Math.round(w*dpr); canvas.height=Math.round(h*dpr);
      }
      c.setTransform(dpr,0,0,dpr,0,0); c.clearRect(0,0,w,h);
      const {width,height,grid,shapes}=scene;
      const a=Math.abs(Math.cos(this.angle)), b=Math.abs(Math.sin(this.angle));
      const tilt=this.tilt ? .63 : 1;
      const k=this.scale*Math.min((w-22)/(width*a+height*b),(h-32)/((width*b+height*a)*tilt));
      this.dx=clamp(this.dx,-w*this.scale*.46,w*this.scale*.46);
      this.dy=clamp(this.dy,-h*this.scale*.46,h*this.scale*.46);
      const m = new DOMMatrix().translate(w/2+this.dx,h/2+this.dy+(this.tilt ? 10 : 0))
        .scale(k,k*tilt).rotate(this.angle*180/Math.PI).translate(-width/2,-height/2);
      this.inverse=m.inverse();
      const point=([x,y]) => [(m.a*x+m.c*y)/grid+m.e,(m.b*x+m.d*y)/grid+m.f];
      c.save(); c.transform(m.a,m.b,m.c,m.d,m.e,m.f); c.imageSmoothingEnabled=false;
      c.drawImage(this.base,0,0); c.restore();
      const polygon=(points,stroke,fill,line=1.6) => {
        c.beginPath(); for(const [x,y] of points) c.lineTo(x,y);
        if(points.length>2 && fill) { c.closePath(); c.fillStyle=fill; c.fill(); }
        if(stroke) {c.strokeStyle=stroke; c.lineWidth=line; c.stroke();}
      };
      const dot=([x,y],r,color) => {
        c.beginPath(); c.arc(x,y,r,0,2*Math.PI); c.fillStyle=color; c.fill();
        c.strokeStyle='white'; c.lineWidth=1.5; c.stroke();
      };
      for (const [kind,list] of shapes) {
        if (kind==='charger_location') dot(point(list[0]),6,'#14764e');
        if (kind==='obstacle' && this.layers.has('Obstacles')) dot(point(list[0]),5,'#ec752a');
        if (kind==='carpet' ? !this.layers.has('Carpets') : kind!=='active_zone' && !this.layers.has('Restrictions')) continue;
        if (strokes[kind] && kind!=='path') polygon(list.map(point),strokes[kind],strokes[kind]+'30');
      }
      // Orthographic extrusion: sort wall and furniture faces from back to front.
      const faces=[];
      const solid=(footprint,z,top,side) => {
        const base=footprint.map(point), roof=base.map(([x,y])=>[x,y-z]);
        if (z) for (let i=0;i<base.length;i++) {
          const j=(i+1)%base.length;
          faces.push([(base[i][1]+base[j][1])/2,[base[i],base[j],roof[j],roof[i]],side]);
        }
        faces.push([Math.max(...base.map(p=>p[1]))+.1,roof,top]);
      };
      if (this.tilt) for (const [p,q] of scene.walls) {
        const x=q[0]-p[0],y=q[1]-p[1],s=45/Math.hypot(x,y);
        solid([p,q,[q[0]-y*s,q[1]+x*s],[p[0]-y*s,p[1]+x*s]],Math.min(50,900*k/grid),'#ecf2fa','#627990b8');
      }
      if (this.layers.has('Furniture')) for (const [x,y,fw,fh,angle] of scene.furniture) {
        const r=angle*Math.PI/180, ca=Math.cos(r),sa=Math.sin(r);
        const corners=[[-1,-1],[1,-1],[1,1],[-1,1]].map(([u,v])=>
          [x+(u*fw*ca-v*fh*sa)/2,y+(u*fw*sa+v*fh*ca)/2]);
        solid(corners,this.tilt ? Math.min(34,550*k/grid) : 0,'#e6dac8','#987d65');
      }
      faces.sort((a,b)=>a[0]-b[0]);
      for(const [,pts,color] of faces) polygon(pts,'#49566a88',color,.8);
      let robot=this.position;
      if (this.layers.has('Path')) {
        let count=Math.max(1,Math.ceil(this.length*this.slider.value/100));
        for(const path of this.paths) {
          if (!count) break;
          const visible=path.slice(0,count);
          const line=visible.map(point);
          if (this.followTrail && this.slider.value==='100' && path===this.paths.at(-1)) {
            line[line.length-1]=point(robot);
          }
          polygon(line,'#40618a85',null,3.8); polygon(line,'white',null,1.9);
          if (this.slider.value!=='100') robot=[...visible.at(-1),0];
          count-=visible.length;
        }
      }
      if (this.layers.has('Rooms')) {
        c.font='500 12px system-ui'; c.textAlign='center'; c.textBaseline='middle';
        for (const [id,label] of this.labels) {
          if (!label.point) continue;
          const [x,y]=point(label.point), selected=this.selected.has(String(id));
          const name=(selected?'✓ ':'')+scene.rooms[id];
          const width=Math.min(110,c.measureText(name).width)+12;
          c.fillStyle=selected?'#05605e':'#ffffffdd'; c.beginPath(); c.roundRect(x-width/2,y-10,width,20,10); c.fill();
          c.fillStyle=selected?'white':'#1c344b'; c.fillText(name,x,y,110);
        }
      }
      if(robot) {
        const [x,y]=point(robot);
        c.save(); c.translate(x,y);
        dot([0,0],9,scene.position_source === 'last_known' ? '#58758b' : '#076db9');
        if (robot[2] != null) {
          c.rotate(this.angle+robot[2]*Math.PI/180);
          polygon([[8,0],[-3,-5],[-1,0],[-3,5]],null,'white');
        }
        c.restore();
      }
    }
  }
  if (!customElements.get('moha-floor')) customElements.define('moha-floor',MohaFloor);
})();
