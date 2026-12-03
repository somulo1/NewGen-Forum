-- The emailed link step no longer also asks for a second code: the link's own secret already proves possession of the
-- inbox, so a code here only added friction. The columns that held it are gone with it.
alter table hub.password_resets drop column link_otp_hash, drop column link_tries;
