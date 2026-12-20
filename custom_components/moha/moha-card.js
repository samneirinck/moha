// Home Assistant dashboard module. Keep the map and controls mounted across state updates.
const features = { send_command: 256, start: 8192, pause: 4, stop: 8, return_to_base: 16, locate: 512, clean_area: 16384, clean_spot: 1024 };
const companions = {
  cleaning_progress: 'sensor', dock_status: 'sensor',
  saved_map: 'image', battery: 'sensor', cleaned_area: 'sensor', cleaning_time: 'sensor',
  cleaning_mode: 'select', fan_speed: 'select', cleangenius: 'select', mop_wetness: 'select',
  clean_water_tank_status: 'sensor', dirty_water_tank_status: 'sensor',
  dust_bag_status: 'sensor', detergent_status: 'sensor', fault: 'sensor',
};
const available = state => state && !['unknown', 'unavailable'].includes(state.state);

class MohaCardEditor extends HTMLElement {
  constructor() {
    super();
    const form = this.form = document.createElement('ha-form');
    form.schema = [
      { name: 'entity', required: true, selector: { entity: { filter: { domain: 'vacuum', integration: 'moha' } } } },
      { name: 'name', selector: { text: {} } },
      { name: 'areas', selector: { area: { multiple: true } } },
    ];
    form.computeLabel = field => ({ entity: 'Moha vacuum', name: 'Card name', areas: 'Fallback cleaning areas' })[field.name];
    form.computeHelper = field => field.name === 'areas'
      ? 'Optional. Only used when interactive room selection is unavailable.' : '';
    form.addEventListener('value-changed', event => {
      event.stopPropagation();
      const config = { ...this.config };
      for (const { name } of form.schema) {
        const value = event.detail.value[name];
        if (value?.length) config[name] = value;
        else delete config[name];
      }
      this.setConfig(config);
      this.dispatchEvent(new CustomEvent('config-changed', {
        detail: { config }, bubbles: true, composed: true,
      }));
    });
    this.attachShadow({ mode: 'open' }).append(form);
  }

  set hass(value) { this.form.hass = value; }

  setConfig(config) {
    this.config = config;
    this.form.data = config;
  }
}

class MohaCard extends HTMLElement {
  static getConfigElement() { return document.createElement('moha-card-editor'); }

  static getStubConfig(hass) {
    const robots = Object.values(hass.entities).filter(e =>
      e.platform === 'moha' && e.entity_id.startsWith('vacuum.') && hass.states[e.entity_id]);
    return robots.length === 1 ? { entity: robots[0].entity_id } : {};
  }

  constructor() {
    super();
    const root = this.attachShadow({ mode: 'open' });
    root.innerHTML = `
      <style>
        ha-card { overflow:hidden; color:var(--primary-text-color); }
        [hidden] { display:none !important; }
        header, footer, section, button { display:flex; align-items:center; gap:8px; }
        header { padding:16px; }
        button { font:inherit; border:0; cursor:pointer; color:inherit; background:none;
          justify-content:center; padding:0 12px; min-height:44px; border-radius:24px; }
        button:hover { filter:brightness(.92); background-color:var(--secondary-background-color); }
        button:focus-visible { outline:2px solid var(--primary-color); outline-offset:-2px; }
        button:disabled { cursor:default; opacity:.5; }
        #info { text-align:left; justify-content:start; padding:0; flex:1; min-width:0; }
        #info ha-icon { background:rgba(var(--rgb-primary-color),.13); color:var(--primary-color);
          border-radius:50%; padding:10px; }
        #info span { min-width:0; }
        b { display:block; font-size:16px; font-weight:500; overflow:hidden; white-space:nowrap; text-overflow:ellipsis; }
        small { font-size:12px; color:var(--secondary-text-color); }
        section { justify-content:space-evenly; text-align:center; padding:0 12px 14px; }
        section > div { flex:1; }
        section > div + div { border-inline-start:1px solid var(--divider-color); }
        #map { width:100%; height:clamp(210px,34vh,400px); border-radius:0;
          background:var(--secondary-background-color); color:var(--secondary-text-color); }
        #map { position:relative; padding:0; }
        img { width:100%; height:100%; object-fit:contain; }
        #canvas { position:absolute; inset:0; cursor:crosshair; touch-action:none; user-select:none; }
        #canvas i { position:absolute; box-sizing:border-box; border:2px solid var(--primary-color);
          background:rgba(var(--rgb-primary-color),.22); pointer-events:none; }
        #progress { display:flex; align-items:center; gap:12px; padding:0 16px 10px; }
        progress { flex:1; min-width:0; accent-color:var(--primary-color); }
        #editor { padding:8px 16px; }
        #editor nav, #station nav { padding:6px 0; flex-wrap:wrap; }
        select, input { font:inherit; border:1px solid var(--divider-color); border-radius:8px;
          color:inherit; background:var(--card-background-color); padding:8px; max-width:100%; min-width:0; }
        #editor input { flex:1; }
        #station nav button { color:var(--primary-color); }
        nav { display:flex; overflow:auto; gap:8px; padding:12px 16px 0; }
        nav button, footer button { background:var(--secondary-background-color); flex-shrink:0; }
        nav button { white-space:nowrap; min-height:36px; font-size:13px; }
        nav button[aria-pressed=true] { color:var(--primary-color); box-shadow:inset 0 0 0 1px; }
        #scope { padding:4px; margin:12px 16px 0; border-radius:24px; background:var(--secondary-background-color); }
        #scope button { flex:1; padding:0 6px; }
        #scope button[aria-pressed=true] { background:var(--card-background-color); box-shadow:var(--ha-card-box-shadow); }
        #hint, #fault { display:block; padding:10px 16px 0; text-align:center; }
        #fault { color:var(--error-color); padding:0 16px 12px; }
        #station { margin:0 16px 12px; }
        #station div { display:flex; justify-content:space-between; gap:12px; padding:6px 0; }
        #station span { color:var(--secondary-text-color); text-align:end; }
        footer { padding:16px; flex-wrap:wrap; }
        #primary { flex:1; background:var(--primary-color); color:var(--text-primary-color); font-weight:500; }
        #error { color:var(--error-color); padding:0 16px 16px; }
      </style>
      <ha-card id="empty" hidden><header>Choose a Moha vacuum to preview this card.</header></ha-card>
      <ha-card id="card" hidden>
        <header>
          <button id="info"><ha-icon icon="mdi:robot-vacuum"></ha-icon><span><b id="name"></b><small id="status"></small></span></button>
          <button id="edit" aria-label="Edit map" title="Edit map" aria-expanded="false" aria-controls="editor"><ha-icon icon="mdi:map-marker-edit-outline"></ha-icon></button>
          <button id="locate" aria-label="Find robot" title="Find robot"><ha-icon icon="mdi:map-marker-radius-outline"></ha-icon></button>
        </header>
        <section>
          <div><b id="cleaned_area"></b><small>Area cleaned</small></div>
          <div><b id="cleaning_time"></b><small>Cleaning time</small></div>
          <div><b id="battery"></b><small>Battery</small></div>
        </section>
        <div id="progress" hidden><progress max="100" aria-label="Cleaning progress"></progress><small></small></div>
        <div id="fault" role="status" hidden></div>
        <moha-floor id="floor" hidden></moha-floor>
        <button id="map" aria-label="Saved map"><img alt="Saved floor plan" draggable="false" hidden><span>Map unavailable</span><span id="canvas" hidden></span></button>
        <div id="editor" hidden>
          <small>Changes are saved on the robot.</small>
          <nav><button id="rotate">Rotate 90° left</button><button id="refresh">Refresh saved map</button></nav>
          <nav><select id="segment" aria-label="Room"></select><input id="label" aria-label="New room name" placeholder="New room name" maxlength="32"><button id="rename">Rename</button></nav>
        </div>
        <nav id="scope" aria-label="Cleaning scope">
          <button id="clean_area">Room</button>
          <button id="start">All</button>
          <button id="clean_zone">Zone</button>
          <button id="clean_spot">Spot</button>
        </nav>
        <nav id="zoneTools" hidden><button id="undo">Undo zone</button><button id="clearZones">Clear zones</button></nav>
        <nav id="rooms" aria-label="Cleaning areas"></nav>
        <small id="hint" hidden></small>
        <nav id="settings" aria-label="Cleaning settings">
          <button id="cleangenius" aria-label="CleanGenius"><ha-icon icon="mdi:creation"></ha-icon><span></span></button>
          <button id="cleaning_mode" aria-label="Cleaning mode"><ha-icon icon="mdi:vacuum-outline"></ha-icon><span></span></button>
          <button id="fan_speed" aria-label="Fan speed"><ha-icon icon="mdi:fan"></ha-icon><span></span></button>
          <button id="mop_wetness" aria-label="Mop wetness"><ha-icon icon="mdi:water-outline"></ha-icon><span></span></button>
        </nav>
        <footer>
          <button id="stationButton" aria-controls="station" aria-expanded="false" title="Station status" aria-label="Station status"><ha-icon icon="mdi:home-analytics"></ha-icon></button>
          <button id="return_to_base" aria-label="Dock" title="Dock"><ha-icon icon="mdi:home-import-outline"></ha-icon></button>
          <button id="primary"><ha-icon></ha-icon><span></span></button>
          <button id="stop" aria-label="Stop" title="Stop"><ha-icon icon="mdi:stop"></ha-icon></button>
        </footer>
        <div id="station" hidden>
          <div>Station<span id="dock_status"></span></div>
          <div>Clean water<span id="clean_water_tank_status"></span></div>
          <div>Dirty water<span id="dirty_water_tank_status"></span></div>
          <div>Dust bag<span id="dust_bag_status"></span></div>
          <div>Detergent<span id="detergent_status"></span></div>
          <nav id="manual">
            <button id="wash_mop">Wash mops</button>
            <button id="dry_mop">Dry mops</button>
            <button id="stop_drying">Stop drying</button>
            <button id="empty_dust">Empty dust</button>
          </nav>
        </div>
        <div id="error" role="alert" hidden></div>
      </ha-card>`;
    this.el = Object.fromEntries([...root.querySelectorAll('[id]')].map(node => [node.id, node]));
    this.el.floor.addEventListener('scene-ready', () => this.update());
    this.el.floor.addEventListener('wifi-request', () => {
      if (this.version && !this.busy) this.command('request_wifi_map', {map_version: this.version});
    });
    this.el.floor.addEventListener('room-tap', event => {
      if (!this.nativeRooms || this.busy || this.el.scope.hidden || this.el.clean_area.disabled) return;
      this.scope = 'clean_area';
      this.toggleRoom(event.detail);
    });
    // Only dashboards displaying Moha need the renderer. The file:// simulator
    // preloads it as a classic script instead of importing an ES module.
    if (!customElements.get('moha-floor') && window.location.protocol !== 'file:') {
      import('./moha-floor.js').then(() => this.update())
        .catch(() => console.warn('Moha: interactive renderer unavailable'));
    }
    const img = root.querySelector('img');
    img.onload = () => {
      img.hidden = false;
      img.nextElementSibling.hidden = true;
      this.update();
    };
    img.onerror = () => {
      img.hidden = true;
      img.nextElementSibling.hidden = false;
      this.update();
    };
    const { el } = this;
    el.edit.onclick = () => {
      el.editor.hidden = !el.editor.hidden;
      el.edit.setAttribute('aria-expanded', String(!el.editor.hidden));
    };
    el.rotate.onclick = () => {
      if (window.confirm('Rotate the saved map 90° left on the robot?')) {
        this.command('rotate_map', { map_version: this.version, angle: (this.angle + 90) % 360 });
      }
    };
    el.refresh.onclick = () => this.command('request_saved_map');
    el.rename.onclick = () => {
      const name = el.label.value.trim();
      if (name && window.confirm('Rename this room on the robot to “' + name + '”?')) {
        this.command('rename_room', { map_version: this.version, segment: el.segment.value, name });
      }
    };
    for (const button of el.manual.children) button.onclick = () => this.command(button.id);
    el.undo.onclick = () => { this.zones.pop(); this.update(); };
    el.clearZones.onclick = () => { this.zones = []; this.update(); };
    el.canvas.onpointerdown = event => {
      if (this.busy || this.drag || event.button !== 0 || this.zones.length >= 5) return;
      const start = this.point(event);
      if (!start) return;
      el.canvas.setPointerCapture(event.pointerId);
      this.drag = { id: event.pointerId, start };
    };
    el.canvas.onpointermove = event => {
      if (this.drag?.id !== event.pointerId) return;
      this.drawZones([...this.drag.start, ...this.point(event, true)]);
    };
    el.canvas.onpointerup = event => {
      if (this.drag?.id !== event.pointerId) return;
      const [x, y] = this.drag.start;
      const [u, v] = this.point(event, true);
      if (x !== u && y !== v) this.zones.push([x, y, u, v]);
      this.drag = null;
      this.update();
    };
    el.canvas.onlostpointercapture = () => { this.drag = null; this.drawZones(); };
    for (const action of ['locate', 'return_to_base', 'stop']) {
      this.el[action].onclick = () => this.run(action);
    }
    this.el.primary.onclick = () => {
      if (this.action === 'clean_zone') {
        return this.command('clean_zone', { map_version: this.version, zones: this.zones });
      }
      if (this.action === 'clean_area' && this.nativeRooms) {
        return this.command('clean_rooms', { map_version: this.version, segments: [...this.selected] });
      }
      return this.run(this.action);
    };
    for (const button of this.el.scope.children) {
      button.onclick = () => {
        this.scope = button.id;
        this.el.error.hidden = true;
        this.update();
      };
    }
    this.el.stationButton.onclick = () => {
      this.el.station.hidden = !this.el.station.hidden;
      this.el.stationButton.setAttribute('aria-expanded', String(!this.el.station.hidden));
    };
  }

  setConfig(config) {
    if (config.entity && !config.entity.startsWith('vacuum.')) throw new Error('Choose a vacuum entity');
    if (config.areas != null && (!Array.isArray(config.areas) || config.areas.some(id => typeof id !== 'string' || !id))) {
      throw new Error('areas must be a list of Home Assistant area IDs');
    }
    this.config = config;
    this.version = null;
    this.el.map.querySelector('img').removeAttribute('src');
    this.zones = [];
    this.scope = 'start';
    this.selected = new Set();
    this.el.error.hidden = true;
    this.roomSource = null;
    this.update();
  }

  toggleRoom(id) {
    if (!this.selected.delete(id)) this.selected.add(id);
    this.update();
  }

  updateRooms(map, interactive) {
    const rooms = map?.attributes.rooms;
    this.nativeRooms = !!(interactive && rooms && Object.keys(rooms).length);
    const source = this.nativeRooms ? this.version : 'areas';
    if (this.roomSource === source) return;
    this.roomSource = source;
    this.selected.clear();
    this.el.rooms.replaceChildren();
    const ids = this.nativeRooms ? Object.keys(rooms) : new Set(this.config.areas);
    for (const id of ids) {
      const button = document.createElement('button');
      button.value = id;
      button.onclick = () => this.toggleRoom(id);
      this.el.rooms.append(button);
    }
  }

  set hass(value) {
    this.ha = value;
    this.update();
  }

  moreInfo(entityId) {
    this.dispatchEvent(new CustomEvent('hass-more-info', {
      bubbles: true, composed: true, detail: { entityId },
    }));
  }

  // object-fit: contain leaves margins outside the actual floor plan.
  imageBounds() {
    const img = this.el.map.querySelector('img');
    const box = img.getBoundingClientRect();
    const scale = Math.min(box.width / img.naturalWidth, box.height / img.naturalHeight);
    const w = img.naturalWidth * scale, h = img.naturalHeight * scale;
    return { box, w, h, dx: (box.width - w) / 2, dy: (box.height - h) / 2 };
  }

  point(event, clamp = false) {
    const { box, w, h, dx, dy } = this.imageBounds();
    const x = (event.clientX - box.left - dx) / w, y = (event.clientY - box.top - dy) / h;
    if (!clamp && (x < 0 || x > 1 || y < 0 || y > 1)) return null;
    return [x, y].map(n => Math.round(Math.max(0, Math.min(1, n)) * 10000));
  }

  drawZones(preview) {
    const canvas = this.el.canvas;
    if (canvas.hidden || !this.zones) return;
    const { w, h, dx, dy } = this.imageBounds();
    canvas.replaceChildren();
    for (const [x, y, u, v] of preview ? [...this.zones, preview] : this.zones) {
      const rect = document.createElement('i');
      rect.style.left = dx + Math.min(x, u) * w / 10000 + 'px';
      rect.style.top = dy + Math.min(y, v) * h / 10000 + 'px';
      rect.style.width = Math.abs(x - u) * w / 10000 + 'px';
      rect.style.height = Math.abs(y - v) * h / 10000 + 'px';
      canvas.append(rect);
    }
  }

  connectedCallback() {
    this.observer = new ResizeObserver(() => this.drawZones());
    this.observer.observe(this.el.map);
  }

  disconnectedCallback() {
    this.observer?.disconnect();
  }

  command(command, params) {
    return this.run('send_command', { command, ...(params && { params }) });
  }

  async run(action, extra = {}) {
    if (this.busy) return;
    const config = this.config;
    this.busy = true;
    this.el.error.hidden = true;
    this.update();
    try {
      const data = { entity_id: config.entity, ...extra };
      if (action === 'clean_area') data.cleaning_area_id = [...this.selected];
      await this.ha.callService('vacuum', action, data);
      if (config === this.config && (['clean_zone','clean_rooms'].includes(extra.command) || ['clean_area', 'clean_spot'].includes(action))) {
        this.zones = [];
        this.selected.clear();
        this.scope = 'start';
      }
    } catch (error) {
      if (config === this.config) {
        this.el.error.textContent = error.message || 'Command failed';
        this.el.error.hidden = false;
      }
    } finally {
      this.busy = false;
      this.update();
    }
  }

  update() {
    const { ha, config, el } = this;
    if (!ha || !config) return;
    el.empty.hidden = !!config.entity;
    el.card.hidden = !config.entity;
    if (!config.entity) return;
    const vacuum = ha.states[config.entity];
    const device = ha.entities[config.entity]?.device_id;
    if (device !== this.device || ha.entities !== this.registry) {
      this.registry = ha.entities;
      this.device = device;
      const ids = device ? Object.values(ha.entities).filter(e => e.device_id === device).map(e => e.entity_id) : [];
      this.ids = {};
      for (const [key, domain] of Object.entries(companions)) {
        this.ids[key] = ids.find(id => id.startsWith(`${domain}.`) && id.endsWith(`_${key}`)
          && !id.endsWith(`_total_${key}`) && !id.endsWith(`_extended_${key}`));
      }
    }
    const state = key => ha.states[config[key] ?? this.ids[key]];
    const display = s => available(s) ? ha.formatEntityState(s) : '—';
    el.name.textContent = config.name || vacuum?.attributes.friendly_name || config.entity;
    el.status.textContent = vacuum ? ha.formatEntityState(vacuum) : 'Entity not found';
    el.info.disabled = !vacuum;
    el.info.onclick = () => this.moreInfo(config.entity);
    for (const key of ['battery', 'cleaning_time', 'cleaned_area']) el[key].textContent = display(state(key));

    const map = state('saved_map');
    const picture = map?.attributes.entity_picture;
    const img = el.map.querySelector('img');
    el.map.onclick = () => {
      if (map && this.scope !== 'clean_zone') this.moreInfo(map.entity_id);
    };
    const version = available(map) && picture ? map.attributes.map_version : undefined;
    if (version !== this.version) {
      this.version = version;
      this.drag = null;
      this.zones = [];
      img.hidden = true;
      el.label.value = '';
      el.segment.replaceChildren();
      for (const [id, name] of Object.entries(map?.attributes.rooms || {})) {
        const option = document.createElement('option');
        option.value = id;
        option.textContent = name;
        el.segment.append(option);
      }
      this.angle = map?.attributes.angle;
    }
    if (picture && available(map)) {
      const src = `${picture}${picture.includes('?') ? '&' : '?'}v=${encodeURIComponent(map.last_updated)}`;
      if (img.getAttribute('src') !== src) img.src = src;
    } else {
      img.removeAttribute('src');
      img.hidden = true;
      img.nextElementSibling.hidden = false;
    }
    const fault = state('fault');
    el.fault.hidden = !available(fault) || Number(fault.attributes.raw_code) === 0;
    el.fault.textContent = display(fault);
    for (const span of el.station.querySelectorAll('span')) {
      const reading = state(span.id);
      span.parentElement.hidden = !reading;
      span.textContent = display(reading);
    }
    const supports = key => Boolean(vacuum?.attributes.supported_features & features[key]);
    const disabled = this.busy || !available(vacuum);
    const dock = state('dock_status');
    const canLoad = version && ha.callApi && (!device || ha.entities[map.entity_id]?.device_id === device);
    el.floor.load?.(ha, canLoad ? map : null);
    const interactive = !!(canLoad && el.floor.scene?.version === version);
    this.updateRooms(map, interactive && supports('send_command'));
    if (el.floor.refreshWifi) el.floor.refreshWifi.disabled = disabled || !supports('send_command');
    const drying = dock?.state === 'drying';
    el.manual.hidden = !supports('send_command') || !dock;
    el.stationButton.hidden = [...el.station.children].every(row => row.hidden);
    if (el.stationButton.hidden) {
      el.station.hidden = true;
      el.stationButton.setAttribute('aria-expanded', 'false');
    }
    el.stop_drying.hidden = !drying;
    for (const button of el.manual.children) {
      if (button.id !== 'stop_drying') button.hidden = drying;
      button.disabled = disabled || (!drying && (vacuum?.state !== 'docked' || dock?.state !== 'idle'));
    }
    el.edit.hidden = !map || !supports('send_command');
    if (el.edit.hidden) {
      el.editor.hidden = true;
      el.edit.setAttribute('aria-expanded', 'false');
    }
    el.refresh.disabled = disabled;
    el.rotate.disabled = disabled || !version || !['idle', 'docked'].includes(vacuum?.state);
    el.rename.disabled = el.rotate.disabled || !el.segment.children.length;
    const smart = available(state('cleangenius')) && state('cleangenius').state !== 'Off';
    for (const key of ['cleangenius', 'cleaning_mode', 'fan_speed', 'mop_wetness']) {
      const setting = state(key);
      el[key].hidden = !setting || (smart && key !== 'cleangenius');
      el[key].disabled = !setting || setting.state === 'unavailable';
      el[key].querySelector('span').textContent = key === 'cleangenius'
        ? `CleanGenius · ${display(setting)}` : display(setting);
      el[key].onclick = () => this.moreInfo(setting.entity_id);
    }
    el.settings.hidden = [...el.settings.children].every(button => button.hidden);

    const active = vacuum?.state === 'cleaning';
    const paused = vacuum?.state === 'paused';
    const progress = state('cleaning_progress');
    el.progress.hidden = !(active || paused) || !available(progress);
    if (!el.progress.hidden) {
      el.progress.querySelector('progress').value = Number(progress.state);
      el.progress.querySelector('small').textContent = display(progress);
    }
    if (active || paused) {
      this.zones = [];
      this.selected.clear();
      this.scope = 'start';
    }
    el.clean_area.hidden = !this.nativeRooms && (!config.areas?.length || !supports('clean_area'));
    el.clean_spot.hidden = !supports('clean_spot');
    el.clean_zone.hidden = this.scope !== 'clean_zone' && (!version || !supports('send_command'));
    el.scope.hidden = active || paused || (el.clean_area.hidden && el.clean_spot.hidden && el.clean_zone.hidden);
    for (const button of el.scope.children) {
      button.setAttribute('aria-pressed', String(this.scope === button.id));
      button.disabled = disabled;
    }
    const room = this.scope === 'clean_area';
    const spot = this.scope === 'clean_spot';
    const zone = this.scope === 'clean_zone';
    el.floor.hidden = !interactive || zone;
    el.map.hidden = !map || !el.floor.hidden;
    el.floor.select?.(room && this.nativeRooms ? this.selected : []);
    el.canvas.hidden = !zone || img.hidden || !version || !supports('send_command');
    if (el.canvas.hidden) this.drag = null;
    else if (!this.drag) this.drawZones();
    el.zoneTools.hidden = !zone || !this.zones.length;
    el.undo.disabled = el.clearZones.disabled = disabled;
    el.rooms.hidden = !room || el.clean_area.hidden;
    el.hint.hidden = !spot && !zone && !(room && !this.selected.size);
    el.hint.textContent = zone && el.canvas.hidden ? 'Waiting for the saved map.'
      : zone ? 'Drag on the map to draw up to five zones, each at least 0.5 m × 0.5 m.'
      : spot ? 'Cleans around the robot. Requires an idle robot with a fresh map position.'
      : 'Select one or more rooms.';
    for (const button of el.rooms.children) {
      const id = button.value;
      button.textContent = this.nativeRooms ? map.attributes.rooms[id] : ha.areas[id]?.name || id;
      button.setAttribute('aria-pressed', String(this.selected.has(id)));
      button.disabled = disabled;
    }
    this.action = active ? 'pause' : this.scope;
    el.primary.hidden = !supports('start') && !supports('pause');
    const feature = zone || (room && this.nativeRooms) ? 'send_command' : this.action;
    el.primary.disabled = disabled || !supports(feature) || vacuum.state === 'returning'
      || (zone && (!this.zones.length || el.canvas.hidden || !['idle', 'docked'].includes(vacuum.state)))
      || (room && !this.selected.size) || (spot && vacuum.state !== 'idle');
    el.primary.querySelector('ha-icon').setAttribute('icon', active ? 'mdi:pause' : 'mdi:play');
    el.primary.querySelector('span').textContent = active ? 'Pause' : paused ? 'Resume'
      : zone ? 'Clean zones' : room ? 'Clean selected' : spot ? 'Clean spot' : 'Start cleaning';
    for (const key of ['locate', 'return_to_base', 'stop']) {
      el[key].hidden = !supports(key) || (key === 'stop' && !active && !paused && vacuum?.state !== 'returning')
        || (key === 'return_to_base' && vacuum?.state === 'docked');
      el[key].disabled = disabled || (key !== 'locate' && vacuum.state === 'docked');
    }
    this.shadowRoot.querySelector('footer').hidden = el.primary.hidden && el.stop.hidden && el.return_to_base.hidden;
  }
}

// An older dashboard may still load the unversioned resource as well.
if (!customElements.get('moha-card-editor')) customElements.define('moha-card-editor', MohaCardEditor);
if (!customElements.get('moha-card')) customElements.define('moha-card', MohaCard);
window.customCards ??= [];
if (!window.customCards.some(card => card.type === 'moha-card')) {
  window.customCards.push({ type: 'moha-card', name: 'Moha', preview: true,
    description: 'Robot map, cleaning progress and room controls.' });
}
