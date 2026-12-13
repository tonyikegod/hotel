CREATE TRIGGER listing_changes AFTER UPDATE OF name,phone,city,state,area,address,lat_e6,lng_e6,booking_enabled,billing_state,suspended ON tenants BEGIN
 UPDATE listings SET dirty=dirty+1 WHERE tenant_id=new.id;
END;
CREATE TRIGGER listing_photo AFTER INSERT ON photos BEGIN UPDATE listings SET dirty=dirty+1 WHERE tenant_id=new.tenant_id; END;
CREATE TRIGGER listing_photo_deleted AFTER DELETE ON photos BEGIN UPDATE listings SET dirty=dirty+1 WHERE tenant_id=old.tenant_id; END;
CREATE TRIGGER listing_contact AFTER INSERT ON public_pages BEGIN UPDATE listings SET dirty=dirty+1 WHERE tenant_id=new.tenant_id; END;
CREATE TRIGGER listing_edit AFTER UPDATE ON public_pages BEGIN UPDATE listings SET dirty=dirty+1 WHERE tenant_id=new.tenant_id; END;
