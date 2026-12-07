-- 001_init.sql: Initial Cascade Give Postgres schema

CREATE TABLE IF NOT EXISTS organizations (
    id              UUID PRIMARY KEY,
    name            TEXT NOT NULL,
    mission         TEXT NOT NULL,
    wallet_address  TEXT NOT NULL UNIQUE,
    private_key_hex TEXT NOT NULL,
    api_token_hash  TEXT NOT NULL UNIQUE,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS campaigns (
    id                   UUID PRIMARY KEY,
    org_id               UUID NOT NULL REFERENCES organizations(id),
    name                 TEXT NOT NULL,
    description          TEXT NOT NULL,
    token_address        TEXT NOT NULL,
    beneficiary_address  TEXT NOT NULL,
    contract_address     TEXT NOT NULL UNIQUE,
    nft_contract_address TEXT NOT NULL UNIQUE,
    end_time             TIMESTAMPTZ NOT NULL,
    status               TEXT NOT NULL CHECK (status IN ('in_progress', 'ended')),
    seed_block           BIGINT NOT NULL,
    last_scanned_block   BIGINT NOT NULL,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE IF NOT EXISTS donations (
    id            UUID PRIMARY KEY,
    campaign_id   UUID NOT NULL REFERENCES campaigns(id),
    donor_address TEXT NOT NULL,
    amount        NUMERIC(78, 0) NOT NULL,
    block_number  BIGINT NOT NULL,
    tx_hash       TEXT NOT NULL,
    log_index     INT NOT NULL,
    UNIQUE (tx_hash, log_index)
);

CREATE TABLE IF NOT EXISTS matching_donors (
    id               UUID PRIMARY KEY,
    campaign_id      UUID NOT NULL REFERENCES campaigns(id),
    donor_address    TEXT NOT NULL,
    committed_amount NUMERIC(78, 0) NOT NULL,
    status           TEXT NOT NULL CHECK (status IN ('in_progress', 'settled')),
    matched_amount   NUMERIC(78, 0),
    refunded_amount  NUMERIC(78, 0),
    block_number     BIGINT NOT NULL,
    tx_hash          TEXT NOT NULL,
    UNIQUE (campaign_id, donor_address)
);

CREATE TABLE IF NOT EXISTS impact_nfts (
    id                     UUID PRIMARY KEY,
    campaign_id            UUID NOT NULL REFERENCES campaigns(id),
    token_id               NUMERIC(78, 0) NOT NULL,
    donor_address          TEXT NOT NULL,
    matching_donor_address TEXT NOT NULL,
    impact_amount          NUMERIC(78, 0) NOT NULL,
    tx_hash                TEXT NOT NULL,
    burned                 BOOLEAN NOT NULL DEFAULT FALSE,
    UNIQUE (campaign_id, token_id)
);

CREATE INDEX IF NOT EXISTS idx_campaigns_org_id
    ON campaigns (org_id);

CREATE INDEX IF NOT EXISTS idx_campaigns_status
    ON campaigns (status);

CREATE INDEX IF NOT EXISTS idx_donations_campaign_block_log
    ON donations (campaign_id, block_number, log_index);

CREATE INDEX IF NOT EXISTS idx_impact_nfts_campaign_donor
    ON impact_nfts (campaign_id, donor_address);
