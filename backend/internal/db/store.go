package db

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/troycurtisjr/cascade-give/internal/domain"
)

// PostgresStore implements domain.Store backed by a pgxpool.Pool.
type PostgresStore struct {
	pool *pgxpool.Pool
}

// NewPostgresStore returns a new PostgresStore bound to pool.
func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore {
	return &PostgresStore{pool: pool}
}

func (s *PostgresStore) checkPool() error {
	if s == nil || s.pool == nil {
		return fmt.Errorf("nil database pool: %w", domain.ErrValidation)
	}
	return nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func classifyPgError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("%v: %w", err, domain.ErrNotFound)
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505": // unique_violation
			return fmt.Errorf("%s (%s): %w", pgErr.Message, pgErr.ConstraintName, domain.ErrConflict)
		case "23503": // foreign_key_violation
			return fmt.Errorf("%s (%s): %w", pgErr.Message, pgErr.ConstraintName, domain.ErrNotFound)
		case "23514", "22P02", "22003": // check_violation, invalid_text_representation, numeric_value_out_of_range
			return fmt.Errorf("%s: %w", pgErr.Message, domain.ErrValidation)
		}
	}
	return err
}

func resolveOrGenerateID(id string) (string, error) {
	if id == "" {
		return uuid.NewString(), nil
	}
	parsed, err := uuid.Parse(id)
	if err != nil {
		return "", fmt.Errorf("invalid uuid %q: %w", id, domain.ErrValidation)
	}
	return parsed.String(), nil
}

func validateRequiredUUID(id, field string) (string, error) {
	if id == "" {
		return "", fmt.Errorf("missing %s: %w", field, domain.ErrValidation)
	}
	parsed, err := uuid.Parse(id)
	if err != nil {
		return "", fmt.Errorf("invalid %s %q: %w", field, id, domain.ErrValidation)
	}
	return parsed.String(), nil
}

func parseLookupUUID(id string) (string, bool) {
	parsed, err := uuid.Parse(id)
	if err != nil {
		return "", false
	}
	return parsed.String(), true
}

func escapeLikePattern(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

func optionalTimestamp(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	utc := t.UTC()
	return &utc
}

// CreateOrganization inserts a new organization record and updates org.ID and org.CreatedAt.
func (s *PostgresStore) CreateOrganization(ctx context.Context, org *domain.Organization) error {
	if org == nil {
		return fmt.Errorf("nil organization: %w", domain.ErrValidation)
	}
	if strings.TrimSpace(org.Name) == "" {
		return fmt.Errorf("organization name is required: %w", domain.ErrValidation)
	}
	if strings.TrimSpace(org.Mission) == "" {
		return fmt.Errorf("organization mission is required: %w", domain.ErrValidation)
	}
	if org.WalletAddress == (common.Address{}) {
		return fmt.Errorf("organization wallet_address is required: %w", domain.ErrValidation)
	}
	if strings.TrimSpace(org.PrivateKeyHex) == "" {
		return fmt.Errorf("organization private_key_hex is required: %w", domain.ErrValidation)
	}
	if strings.TrimSpace(org.APITokenHash) == "" {
		return fmt.Errorf("organization api_token_hash is required: %w", domain.ErrValidation)
	}

	id, err := resolveOrGenerateID(org.ID)
	if err != nil {
		return err
	}
	if err := s.checkPool(); err != nil {
		return err
	}

	var storedID string
	var createdAt time.Time
	err = s.pool.QueryRow(ctx, `
		INSERT INTO organizations (
			id, name, mission, wallet_address, private_key_hex, api_token_hash, created_at
		) VALUES (
			$1, $2, $3, $4, $5, $6, COALESCE($7, NOW())
		)
		RETURNING id, created_at
	`,
		id,
		org.Name,
		org.Mission,
		NormalizeAddress(org.WalletAddress),
		org.PrivateKeyHex,
		org.APITokenHash,
		optionalTimestamp(org.CreatedAt),
	).Scan(&storedID, &createdAt)
	if err != nil {
		return fmt.Errorf("create organization: %w", classifyPgError(err))
	}

	org.ID = storedID
	org.CreatedAt = createdAt.UTC()
	return nil
}

// GetOrganization retrieves an organization by UUID, returning domain.ErrNotFound if absent.
func (s *PostgresStore) GetOrganization(ctx context.Context, id string) (*domain.Organization, error) {
	orgID, ok := parseLookupUUID(id)
	if !ok {
		return nil, fmt.Errorf("organization %q: %w", id, domain.ErrNotFound)
	}
	if err := s.checkPool(); err != nil {
		return nil, err
	}

	org, err := scanOrganization(s.pool.QueryRow(ctx, `
		SELECT id, name, mission, wallet_address, private_key_hex, api_token_hash, created_at
		FROM organizations
		WHERE id = $1
	`, orgID))
	if err != nil {
		return nil, fmt.Errorf("get organization %s: %w", orgID, classifyPgError(err))
	}
	return org, nil
}

// GetOrganizationByTokenHash looks up an organization by its SHA-256 API token hash,
// returning domain.ErrNotFound when no matching organization exists.
func (s *PostgresStore) GetOrganizationByTokenHash(ctx context.Context, tokenHash string) (*domain.Organization, error) {
	if strings.TrimSpace(tokenHash) == "" {
		return nil, fmt.Errorf("empty api_token_hash: %w", domain.ErrNotFound)
	}
	if err := s.checkPool(); err != nil {
		return nil, err
	}

	org, err := scanOrganization(s.pool.QueryRow(ctx, `
		SELECT id, name, mission, wallet_address, private_key_hex, api_token_hash, created_at
		FROM organizations
		WHERE api_token_hash = $1
	`, tokenHash))
	if err != nil {
		return nil, fmt.Errorf("get organization by token hash: %w", classifyPgError(err))
	}
	return org, nil
}

// ListOrganizations lists all organizations, optionally filtering by case-insensitive substring
// match across name and mission.
func (s *PostgresStore) ListOrganizations(ctx context.Context, query string) ([]domain.Organization, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}

	q := strings.TrimSpace(query)
	var (
		rows pgx.Rows
		err  error
	)
	if q == "" {
		rows, err = s.pool.Query(ctx, `
			SELECT id, name, mission, wallet_address, private_key_hex, api_token_hash, created_at
			FROM organizations
			ORDER BY created_at ASC, id ASC
		`)
	} else {
		pattern := "%" + escapeLikePattern(q) + "%"
		rows, err = s.pool.Query(ctx, `
			SELECT id, name, mission, wallet_address, private_key_hex, api_token_hash, created_at
			FROM organizations
			WHERE name ILIKE $1 ESCAPE '\' OR mission ILIKE $1 ESCAPE '\'
			ORDER BY created_at ASC, id ASC
		`, pattern)
	}
	if err != nil {
		return nil, fmt.Errorf("list organizations: %w", classifyPgError(err))
	}
	defer rows.Close()

	orgs := make([]domain.Organization, 0)
	for rows.Next() {
		org, err := scanOrganization(rows)
		if err != nil {
			return nil, fmt.Errorf("scan organization: %w", err)
		}
		orgs = append(orgs, *org)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate organizations: %w", classifyPgError(err))
	}
	return orgs, nil
}

func scanOrganization(row rowScanner) (*domain.Organization, error) {
	var (
		org       domain.Organization
		walletHex string
		createdAt time.Time
	)
	if err := row.Scan(
		&org.ID,
		&org.Name,
		&org.Mission,
		&walletHex,
		&org.PrivateKeyHex,
		&org.APITokenHash,
		&createdAt,
	); err != nil {
		return nil, err
	}
	walletAddr, err := ParseAddress(walletHex)
	if err != nil {
		return nil, fmt.Errorf("parse wallet_address: %w", err)
	}
	org.WalletAddress = walletAddr
	org.CreatedAt = createdAt.UTC()
	return &org, nil
}

// CreateCampaign inserts a new campaign record and populates campaign.ID, campaign.Status (if empty),
// and campaign.CreatedAt.
func (s *PostgresStore) CreateCampaign(ctx context.Context, campaign *domain.Campaign) error {
	if campaign == nil {
		return fmt.Errorf("nil campaign: %w", domain.ErrValidation)
	}
	orgID, err := validateRequiredUUID(campaign.OrgID, "org_id")
	if err != nil {
		return err
	}
	if strings.TrimSpace(campaign.Name) == "" {
		return fmt.Errorf("campaign name is required: %w", domain.ErrValidation)
	}
	if strings.TrimSpace(campaign.Description) == "" {
		return fmt.Errorf("campaign description is required: %w", domain.ErrValidation)
	}
	if campaign.TokenAddress == (common.Address{}) {
		return fmt.Errorf("campaign token_address is required: %w", domain.ErrValidation)
	}
	if campaign.BeneficiaryAddress == (common.Address{}) {
		return fmt.Errorf("campaign beneficiary_address is required: %w", domain.ErrValidation)
	}
	if campaign.ContractAddress == (common.Address{}) {
		return fmt.Errorf("campaign contract_address is required: %w", domain.ErrValidation)
	}
	if campaign.NFTContractAddress == (common.Address{}) {
		return fmt.Errorf("campaign nft_contract_address is required: %w", domain.ErrValidation)
	}
	if campaign.EndTime.IsZero() {
		return fmt.Errorf("campaign end_time is required: %w", domain.ErrValidation)
	}
	status := campaign.Status
	if status == "" {
		status = domain.CampaignStatusInProgress
	} else if !status.Valid() {
		return fmt.Errorf("invalid campaign status %q: %w", status, domain.ErrValidation)
	}
	if campaign.SeedBlock > math.MaxInt64 {
		return fmt.Errorf("seed_block %d overflows int64: %w", campaign.SeedBlock, domain.ErrValidation)
	}
	if campaign.LastScannedBlock > math.MaxInt64 {
		return fmt.Errorf("last_scanned_block %d overflows int64: %w", campaign.LastScannedBlock, domain.ErrValidation)
	}

	id, err := resolveOrGenerateID(campaign.ID)
	if err != nil {
		return err
	}
	if err := s.checkPool(); err != nil {
		return err
	}

	endTimeUTC := campaign.EndTime.UTC()
	var (
		storedID  string
		createdAt time.Time
	)
	err = s.pool.QueryRow(ctx, `
		INSERT INTO campaigns (
			id, org_id, name, description, token_address, beneficiary_address,
			contract_address, nft_contract_address, end_time, status,
			seed_block, last_scanned_block, created_at
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$7, $8, $9, $10,
			$11, $12, COALESCE($13, NOW())
		)
		RETURNING id, created_at
	`,
		id,
		orgID,
		campaign.Name,
		campaign.Description,
		NormalizeAddress(campaign.TokenAddress),
		NormalizeAddress(campaign.BeneficiaryAddress),
		NormalizeAddress(campaign.ContractAddress),
		NormalizeAddress(campaign.NFTContractAddress),
		endTimeUTC,
		string(status),
		int64(campaign.SeedBlock),
		int64(campaign.LastScannedBlock),
		optionalTimestamp(campaign.CreatedAt),
	).Scan(&storedID, &createdAt)
	if err != nil {
		return fmt.Errorf("create campaign: %w", classifyPgError(err))
	}

	campaign.ID = storedID
	campaign.OrgID = orgID
	campaign.Status = status
	campaign.EndTime = endTimeUTC
	campaign.CreatedAt = createdAt.UTC()
	return nil
}

// GetCampaign retrieves a campaign by UUID, returning domain.ErrNotFound if absent.
func (s *PostgresStore) GetCampaign(ctx context.Context, id string) (*domain.Campaign, error) {
	campaignID, ok := parseLookupUUID(id)
	if !ok {
		return nil, fmt.Errorf("campaign %q: %w", id, domain.ErrNotFound)
	}
	if err := s.checkPool(); err != nil {
		return nil, err
	}

	campaign, err := scanCampaign(s.pool.QueryRow(ctx, `
		SELECT
			id, org_id, name, description, token_address, beneficiary_address,
			contract_address, nft_contract_address, end_time, status,
			seed_block, last_scanned_block, created_at
		FROM campaigns
		WHERE id = $1
	`, campaignID))
	if err != nil {
		return nil, fmt.Errorf("get campaign %s: %w", campaignID, classifyPgError(err))
	}
	return campaign, nil
}

// ListCampaigns lists campaigns matching optional OrgID, Status, and case-insensitive Query
// across campaign name/description and owning organization name/mission.
func (s *PostgresStore) ListCampaigns(ctx context.Context, filter domain.CampaignFilter) ([]domain.Campaign, error) {
	if filter.Status != "" && !filter.Status.Valid() {
		return nil, fmt.Errorf("invalid campaign status %q: %w", filter.Status, domain.ErrValidation)
	}

	var (
		clauses []string
		args    []any
	)
	if filter.OrgID != "" {
		orgID, ok := parseLookupUUID(filter.OrgID)
		if !ok {
			return []domain.Campaign{}, nil
		}
		args = append(args, orgID)
		clauses = append(clauses, "c.org_id = $"+strconv.Itoa(len(args)))
	}
	if filter.Status != "" {
		args = append(args, string(filter.Status))
		clauses = append(clauses, "c.status = $"+strconv.Itoa(len(args)))
	}
	if q := strings.TrimSpace(filter.Query); q != "" {
		args = append(args, "%"+escapeLikePattern(q)+"%")
		placeholder := "$" + strconv.Itoa(len(args))
		clauses = append(clauses, fmt.Sprintf(
			`(c.name ILIKE %s ESCAPE '\' OR c.description ILIKE %s ESCAPE '\' OR o.name ILIKE %s ESCAPE '\' OR o.mission ILIKE %s ESCAPE '\')`,
			placeholder, placeholder, placeholder, placeholder,
		))
	}

	if err := s.checkPool(); err != nil {
		return nil, err
	}

	var sb strings.Builder
	sb.WriteString(`
		SELECT
			c.id, c.org_id, c.name, c.description, c.token_address, c.beneficiary_address,
			c.contract_address, c.nft_contract_address, c.end_time, c.status,
			c.seed_block, c.last_scanned_block, c.created_at
		FROM campaigns c
		JOIN organizations o ON o.id = c.org_id
	`)
	if len(clauses) > 0 {
		sb.WriteString(" WHERE ")
		sb.WriteString(strings.Join(clauses, " AND "))
	}
	sb.WriteString(" ORDER BY c.created_at ASC, c.id ASC")

	rows, err := s.pool.Query(ctx, sb.String(), args...)
	if err != nil {
		return nil, fmt.Errorf("list campaigns: %w", classifyPgError(err))
	}
	defer rows.Close()

	return collectCampaigns(rows)
}

// ListActiveOrScanPendingCampaigns returns campaigns requiring chain monitoring:
// in-progress campaigns, plus ended campaigns that still have unsettled matching donors
// or settled commitments whose minted (non-burned) Impact NFTs have not yet covered matched_amount.
func (s *PostgresStore) ListActiveOrScanPendingCampaigns(ctx context.Context) ([]domain.Campaign, error) {
	if err := s.checkPool(); err != nil {
		return nil, err
	}

	rows, err := s.pool.Query(ctx, `
		SELECT
			c.id, c.org_id, c.name, c.description, c.token_address, c.beneficiary_address,
			c.contract_address, c.nft_contract_address, c.end_time, c.status,
			c.seed_block, c.last_scanned_block, c.created_at
		FROM campaigns c
		WHERE c.status = 'in_progress'
		   OR EXISTS (
		       SELECT 1
		       FROM matching_donors md
		       WHERE md.campaign_id = c.id
		         AND (
		             md.status = 'in_progress'
		             OR (
		                 md.status = 'settled'
		                 AND md.matched_amount > 0
		                 AND COALESCE((
		                     SELECT SUM(n.impact_amount)
		                     FROM impact_nfts n
		                     WHERE n.campaign_id = c.id
		                       AND n.matching_donor_address = md.donor_address
		                       AND NOT n.burned
		                 ), 0) < md.matched_amount
		             )
		         )
		   )
		ORDER BY c.created_at ASC, c.id ASC
	`)
	if err != nil {
		return nil, fmt.Errorf("list active or scan-pending campaigns: %w", classifyPgError(err))
	}
	defer rows.Close()

	return collectCampaigns(rows)
}

// UpdateCampaignScanCursor sets last_scanned_block for campaignID.
func (s *PostgresStore) UpdateCampaignScanCursor(ctx context.Context, campaignID string, lastScannedBlock uint64) error {
	if lastScannedBlock > math.MaxInt64 {
		return fmt.Errorf("last_scanned_block %d overflows int64: %w", lastScannedBlock, domain.ErrValidation)
	}
	id, ok := parseLookupUUID(campaignID)
	if !ok {
		return fmt.Errorf("campaign %q: %w", campaignID, domain.ErrNotFound)
	}
	if err := s.checkPool(); err != nil {
		return err
	}

	tag, err := s.pool.Exec(ctx, `
		UPDATE campaigns
		SET last_scanned_block = $2
		WHERE id = $1
	`, id, int64(lastScannedBlock))
	if err != nil {
		return fmt.Errorf("update campaign scan cursor: %w", classifyPgError(err))
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("campaign %s: %w", id, domain.ErrNotFound)
	}
	return nil
}

// MarkCampaignEnded transitions a campaign's status to 'ended' idempotently.
func (s *PostgresStore) MarkCampaignEnded(ctx context.Context, campaignID string) error {
	id, ok := parseLookupUUID(campaignID)
	if !ok {
		return fmt.Errorf("campaign %q: %w", campaignID, domain.ErrNotFound)
	}
	if err := s.checkPool(); err != nil {
		return err
	}

	tag, err := s.pool.Exec(ctx, `
		UPDATE campaigns
		SET status = 'ended'
		WHERE id = $1
	`, id)
	if err != nil {
		return fmt.Errorf("mark campaign ended: %w", classifyPgError(err))
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("campaign %s: %w", id, domain.ErrNotFound)
	}
	return nil
}

func collectCampaigns(rows pgx.Rows) ([]domain.Campaign, error) {
	campaigns := make([]domain.Campaign, 0)
	for rows.Next() {
		c, err := scanCampaign(rows)
		if err != nil {
			return nil, fmt.Errorf("scan campaign: %w", err)
		}
		campaigns = append(campaigns, *c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate campaigns: %w", classifyPgError(err))
	}
	return campaigns, nil
}

func scanCampaign(row rowScanner) (*domain.Campaign, error) {
	var (
		c                domain.Campaign
		tokenHex         string
		beneficiaryHex   string
		contractHex      string
		nftContractHex   string
		endTime          time.Time
		statusStr        string
		seedBlock        int64
		lastScannedBlock int64
		createdAt        time.Time
	)
	if err := row.Scan(
		&c.ID,
		&c.OrgID,
		&c.Name,
		&c.Description,
		&tokenHex,
		&beneficiaryHex,
		&contractHex,
		&nftContractHex,
		&endTime,
		&statusStr,
		&seedBlock,
		&lastScannedBlock,
		&createdAt,
	); err != nil {
		return nil, err
	}

	var err error
	if c.TokenAddress, err = ParseAddress(tokenHex); err != nil {
		return nil, fmt.Errorf("parse token_address: %w", err)
	}
	if c.BeneficiaryAddress, err = ParseAddress(beneficiaryHex); err != nil {
		return nil, fmt.Errorf("parse beneficiary_address: %w", err)
	}
	if c.ContractAddress, err = ParseAddress(contractHex); err != nil {
		return nil, fmt.Errorf("parse contract_address: %w", err)
	}
	if c.NFTContractAddress, err = ParseAddress(nftContractHex); err != nil {
		return nil, fmt.Errorf("parse nft_contract_address: %w", err)
	}
	status := domain.CampaignStatus(statusStr)
	if !status.Valid() {
		return nil, fmt.Errorf("invalid stored campaign status %q: %w", statusStr, domain.ErrValidation)
	}
	if seedBlock < 0 {
		return nil, fmt.Errorf("negative stored seed_block %d: %w", seedBlock, domain.ErrValidation)
	}
	if lastScannedBlock < 0 {
		return nil, fmt.Errorf("negative stored last_scanned_block %d: %w", lastScannedBlock, domain.ErrValidation)
	}

	c.Status = status
	c.SeedBlock = uint64(seedBlock)
	c.LastScannedBlock = uint64(lastScannedBlock)
	c.EndTime = endTime.UTC()
	c.CreatedAt = createdAt.UTC()
	return &c, nil
}
