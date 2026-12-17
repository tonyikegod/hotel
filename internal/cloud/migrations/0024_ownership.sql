-- Hotel guide and ownership checks (T77).

-- While an ownership question is open, a registered hotel takes no online
-- booking. '' = no question. Only a platform admin changes it.
ALTER TABLE tenants ADD COLUMN ownership_hold TEXT NOT NULL DEFAULT '';
CREATE TRIGGER listing_hold AFTER UPDATE OF ownership_hold ON tenants BEGIN
 UPDATE listings SET dirty=dirty+1 WHERE tenant_id=new.id;
END;

-- super: everything. reviewer: checks hotel guide records, nothing else.
ALTER TABLE admins ADD COLUMN role TEXT NOT NULL DEFAULT 'super' CHECK (role IN ('super','reviewer'));
-- Codes from a phone app (TOTP). The secret is encrypted with HMS_SECRET.
ALTER TABLE admins ADD COLUMN totp BLOB;
ALTER TABLE admins ADD COLUMN totp_on INTEGER NOT NULL DEFAULT 0;
ALTER TABLE admins ADD COLUMN totp_step INTEGER NOT NULL DEFAULT 0; -- last one used: each works once

CREATE TRIGGER admin_audit_no_edit BEFORE UPDATE ON admin_audit BEGIN SELECT RAISE(ABORT, 'the audit log cannot be changed'); END;
CREATE TRIGGER admin_audit_no_delete BEFORE DELETE ON admin_audit BEGIN SELECT RAISE(ABORT, 'the audit log cannot be changed'); END;
