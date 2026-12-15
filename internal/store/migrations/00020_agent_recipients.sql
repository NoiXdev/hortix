-- +goose Up
-- Extra age recipients per agent: the hub encrypts that agent's archives to
-- them as well as to the hub key and encryption.recipients.
-- agent_recipients holds the keys added in the web interface, in entered
-- order (position). config_agent_recipients holds the config file's
-- encryption.agents, replaced as a whole on every reconcile and matched to an
-- agent by name when the effective policy is built.
CREATE TABLE agent_recipients (
    agent_id  TEXT NOT NULL REFERENCES agents(id),
    recipient TEXT NOT NULL,
    position  INTEGER NOT NULL,
    PRIMARY KEY (agent_id, recipient)
);

CREATE TABLE config_agent_recipients (
    name      TEXT NOT NULL,
    recipient TEXT NOT NULL,
    position  INTEGER NOT NULL,
    PRIMARY KEY (name, recipient)
);

-- +goose Down
DROP TABLE config_agent_recipients;
DROP TABLE agent_recipients;
