-- Align existing installs with local MailHog SMTP + shared API key.
UPDATE tenants
SET api_key = 'dev-notify-key',
    updated_at = NOW()
WHERE name = 'Default App';

UPDATE tenant_providers tp
SET provider_name = 'smtp',
    config = '{
        "api_key": "",
        "from_email": "noreply@ngo.local",
        "from_name": "NGO",
        "host": "mailhog",
        "port": "1025"
    }'::jsonb,
    is_default = true
FROM tenants t
WHERE tp.tenant_id = t.id AND t.name = 'Default App';
