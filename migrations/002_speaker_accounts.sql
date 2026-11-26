ALTER TABLE users DROP CONSTRAINT users_role_check;
UPDATE users SET role = 'speaker' WHERE role = 'attendee';
ALTER TABLE users ADD CONSTRAINT users_role_check
    CHECK (role IN ('speaker', 'organizer'));
