// The owner dashboard's "Booking page" tab (T26): the hotel's description,
// amenities, policies, map link, WhatsApp number and photos. Kept apart from
// owner.js so changes to other tabs don't collide with this one.
const mb = b => ((b || 0) / 1048576).toFixed(1) + ' MB';
// The server keeps WhatsApp numbers as 2348031234567; owners know them as 0803 123 4567.
const localPhone = n => /^234\d{10}$/.test(n || '') ? '0' + n.slice(3, 6) + ' ' + n.slice(6, 9) + ' ' + n.slice(9) : (n || '');

function ownerPage() {
  return {
    pg: null, pgForm: { description: '', amenities: '', policies: '', map_url: '', whatsapp: '' }, uploading: '',
    mb,
    posts: [], post:{title:'',body:'',photo_id:0,alt:''},
    postPhotos(){
      const all=this.pg.cover?[{id:this.pg.cover.id,name:'Hotel cover'}]:[];
      for(const r of this.pg.room_types.filter(r=>r.online))r.photos.forEach((p,i)=>all.push({id:p.id,name:r.name+' · '+(i+1)}));
      return all;
    },
    async updatePosts(id){
      if(id&&!confirm('Remove this public update?'))return;
      this.busy=true;
      try{
        this.posts=id?await this.api('DELETE','/posts/'+id):await this.api('POST','/posts',{...this.post,photo_id:Number(this.post.photo_id)});
        if(!id)this.post={title:'',body:'',photo_id:0,alt:''};
        this.toast(id?'Update removed':'Update saved');
      }catch(e){this.toast(e.message,true)}finally{this.busy=false}
    },

    async loadPage() {
      try { this.setPage(await this.api('GET', '/page')); this.posts=await this.api('GET','/posts'); } catch (e) { this.toast(e.message, true); }
    },
    setPage(v) {
      this.pg = v;
      const p = v.page;
      this.pgForm = { description: p.description, amenities: p.amenities, policies: p.policies, map_url: p.map_url, whatsapp: localPhone(p.whatsapp) };
    },
    async savePage() {
      this.busy = true;
      try { this.setPage(await this.api('POST', '/page', this.pgForm)); this.toast('Booking page saved'); }
      catch (e) { this.toast(e.message, true); } finally { this.busy = false; }
    },
    photoURL(p, size) { return this.pg.media_base + p.file + '-' + size + '.jpg'; },
    // upload sends the photo itself as the request body. The server shrinks
    // it, so owners can pick photos straight from their phone.
    async upload(ev, kind, roomTypeId) {
      const files = [...ev.target.files];
      ev.target.value = '';
      for (const f of files) {
        if (f.size > this.pg.limits.upload_bytes) { this.toast(f.name + ' is too large. Choose a photo under ' + mb(this.pg.limits.upload_bytes) + '.', true); continue; }
        this.uploading = kind === 'cover' ? 'cover' : 'room' + roomTypeId;
        try {
          const q = kind === 'cover' ? 'kind=cover' : 'kind=room&room_type_id=' + roomTypeId;
          const res = await fetch('/owner/api/photos?' + q, { method: 'POST', headers: { 'Content-Type': f.type || 'application/octet-stream', Authorization: 'Bearer ' + this.token }, body: f });
          const data = await res.json().catch(() => ({}));
          if (res.status === 401) { this.logout(); return; }
          if (!res.ok) throw new Error(data.error || 'Error ' + res.status);
          this.setPage(data);
          this.toast(kind === 'cover' ? 'Cover photo saved' : 'Photo added');
        } catch (e) { this.toast(f.name + ': ' + e.message, true); break; }
        finally { this.uploading = ''; }
      }
    },
    async deletePhoto(p) {
      if (!confirm('Delete this photo from your booking page?')) return;
      try { this.setPage(await this.api('DELETE', '/photos/' + p.id)); this.toast('Photo deleted'); }
      catch (e) { this.toast(e.message, true); }
    },
  };
}
