package driver

// Finance traceability (migration 00024):
//   - trip_cash_entries: every allowance given to and every return from the
//     driver. Rows are only added; a mistake is fixed with a negative entry.
//     trip.driver_allowance and trip.returned_amount are their running totals.
//   - finance_audit_log: every create, edit and delete of a trip expense or
//     fuel log, with the row before and after, who did it and when.
// The database refuses to edit or delete rows of either table.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/Robotech-Org/driver-management/internal/auth"
	"github.com/Robotech-Org/driver-management/internal/data/dm_svc_db"
	"github.com/Robotech-Org/driver-management/utils/responses"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
)

var (
	ErrInvalidCashEntry  = errors.New("invalid cash entry")
	ErrCashTotalNegative = errors.New("this entry would take the trip's total below 0")
)

const (
	auditTripExpense = "trip_expense"
	auditFuelLog     = "fuel_log"
)

// inTx runs fn in one database transaction: every write in it is saved, or none.
func (s *DriverService) inTx(ctx context.Context, fn func(q *dm_svc_db.Queries) error) error {
	tx, err := s.cfg.DB.Begin(ctx)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback(ctx) // does nothing once committed
	if err := fn(s.queries.WithTx(tx)); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}
	return nil
}

func userRef(userID uuid.UUID) pgtype.UUID {
	return pgtype.UUID{Bytes: userID, Valid: userID != uuid.Nil}
}

// ----- Trip cash ledger -----

type CashEntryInput struct {
	TripID int32
	Type   dm_svc_db.TripCashType
	Amount float64
	Notes  string
	UserID uuid.UUID
}

func (in CashEntryInput) validate() error {
	if !in.Type.Valid() {
		return fmt.Errorf("%w: entry_type must be ALLOWANCE or RETURN", ErrInvalidCashEntry)
	}
	if in.Amount == 0 {
		return fmt.Errorf("%w: amount can't be 0", ErrInvalidCashEntry)
	}
	if in.Amount < 0 && strings.TrimSpace(in.Notes) == "" {
		return fmt.Errorf("%w: a negative (correcting) entry needs notes saying why", ErrInvalidCashEntry)
	}
	return nil
}

// AddTripCashEntry records allowance given to, or money returned by, the driver.
func (s *DriverService) AddTripCashEntry(ctx context.Context, in CashEntryInput) (dm_svc_db.TripCashEntry, error) {
	s.logger.Info("Adding trip cash entry", "tripID", in.TripID, "type", in.Type, "amount", in.Amount)
	if err := in.validate(); err != nil {
		return dm_svc_db.TripCashEntry{}, err
	}
	return addTripCashEntry(ctx, &s.queries, in)
}

// addTripCashEntry takes the queries to use, so callers can run it inside a transaction.
func addTripCashEntry(ctx context.Context, q *dm_svc_db.Queries, in CashEntryInput) (dm_svc_db.TripCashEntry, error) {
	var notes *string
	if n := strings.TrimSpace(in.Notes); n != "" {
		notes = &n
	}
	entry, err := q.AddTripCashEntry(ctx, dm_svc_db.AddTripCashEntryParams{
		TripID:    in.TripID,
		EntryType: in.Type,
		Amount:    in.Amount,
		Notes:     notes,
		CreatedBy: userRef(in.UserID),
	})
	if err == nil {
		return entry, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return dm_svc_db.TripCashEntry{}, fmt.Errorf("failed to add cash entry: %w", err)
	}
	// No row: the trip is missing or deleted, or the total would go below 0.
	totals, err := q.GetTripCashTotalsForUpdate(ctx, in.TripID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !totals.Isactive) {
		return dm_svc_db.TripCashEntry{}, ErrTripNotFound
	}
	if err != nil {
		return dm_svc_db.TripCashEntry{}, fmt.Errorf("failed to get trip: %w", err)
	}
	total := totals.DriverAllowance
	if in.Type == dm_svc_db.TripCashTypeRETURN {
		total = totals.ReturnedAmount
	}
	return dm_svc_db.TripCashEntry{}, fmt.Errorf("%w: %s total is %.2f", ErrCashTotalNegative, strings.ToLower(string(in.Type)), total)
}

func (s *DriverService) ListTripCashEntries(ctx context.Context, tripID int32) ([]dm_svc_db.TripCashEntry, error) {
	exists, err := s.queries.TripExists(ctx, tripID)
	if err != nil {
		return nil, fmt.Errorf("failed to check trip: %w", err)
	}
	if !exists {
		return nil, ErrTripNotFound
	}
	entries, err := s.queries.ListTripCashEntries(ctx, tripID)
	if entries == nil && err == nil {
		entries = []dm_svc_db.TripCashEntry{} // JSON [] instead of null
	}
	return entries, err
}

// setTripCashTotal is for the old "type in the new total" PATCH: it records the
// difference from the current total as an entry. The trip row stays locked
// until the transaction ends, so two edits can't both work from the old total.
func setTripCashTotal(ctx context.Context, q *dm_svc_db.Queries, tripID int32, typ dm_svc_db.TripCashType, newTotal float64, userID uuid.UUID) error {
	totals, err := q.GetTripCashTotalsForUpdate(ctx, tripID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrTripNotFound
	}
	if err != nil {
		return fmt.Errorf("failed to get trip: %w", err)
	}
	current := totals.DriverAllowance
	if typ == dm_svc_db.TripCashTypeRETURN {
		current = totals.ReturnedAmount
	}
	diff := newTotal - current
	if diff == 0 {
		return nil
	}
	_, err = addTripCashEntry(ctx, q, CashEntryInput{
		TripID: tripID,
		Type:   typ,
		Amount: diff,
		Notes:  fmt.Sprintf("Total set to %.2f in a trip edit (was %.2f)", newTotal, current),
		UserID: userID,
	})
	return err
}

// ----- Audit log for trip expenses and fuel logs -----

// addAudit records one change. before/after are the row before and after;
// pass nil for a create's before and a delete's after.
func addAudit(ctx context.Context, q *dm_svc_db.Queries, entityType string, entityID int32, tripID *int32, action string, before, after any, userID pgtype.UUID) error {
	params := dm_svc_db.AddFinanceAuditParams{
		EntityType: entityType,
		EntityID:   entityID,
		TripID:     tripID,
		Action:     action,
		ChangedBy:  userID,
	}
	var err error
	if before != nil {
		if params.OldData, err = json.Marshal(before); err != nil {
			return fmt.Errorf("failed to encode audit data: %w", err)
		}
	}
	if after != nil {
		if params.NewData, err = json.Marshal(after); err != nil {
			return fmt.Errorf("failed to encode audit data: %w", err)
		}
	}
	if err := q.AddFinanceAudit(ctx, params); err != nil {
		return fmt.Errorf("failed to write audit log: %w", err)
	}
	return nil
}

func (s *DriverService) ListFinanceAudit(ctx context.Context, params dm_svc_db.ListFinanceAuditParams) ([]dm_svc_db.FinanceAuditLog, error) {
	if params.EntityType != nil && *params.EntityType != auditTripExpense && *params.EntityType != auditFuelLog {
		return nil, fmt.Errorf("%w: entity_type must be trip_expense or fuel_log", ErrInvalidCostFilter)
	}
	rows, err := s.queries.ListFinanceAudit(ctx, params)
	if rows == nil && err == nil {
		rows = []dm_svc_db.FinanceAuditLog{} // JSON [] instead of null
	}
	return rows, err
}

// ----- Handlers -----

// currentUser is the logged-in user's id from the auth token.
func currentUser(r *http.Request) (uuid.UUID, error) {
	userID, ok := auth.GetUserIDFromContext(r.Context())
	if !ok {
		return uuid.Nil, errors.New("authentication required")
	}
	id, err := uuid.Parse(userID)
	if err != nil {
		return uuid.Nil, errors.New("invalid user ID in token")
	}
	return id, nil
}

// AddTripCashEntry: POST /finance/trip/{id}/cash-entries
// Body: {"entry_type": "ALLOWANCE"|"RETURN", "amount": 2000, "notes": "..."}.
// A negative amount corrects an earlier entry and needs notes.
func (h *DriverHandler) AddTripCashEntry(w http.ResponseWriter, r *http.Request) {
	userID, err := currentUser(r)
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusUnauthorized, w, nil)
		return
	}
	tripID, err := parseIDParam(r, "id")
	if err != nil {
		responses.ErrorJSONResponse(errors.New("invalid trip id"), http.StatusBadRequest, w, nil)
		return
	}
	var req struct {
		EntryType dm_svc_db.TripCashType `json:"entry_type"`
		Amount    float64                `json:"amount"`
		Notes     string                 `json:"notes"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	entry, err := h.service.AddTripCashEntry(r.Context(), CashEntryInput{
		TripID: tripID,
		Type:   req.EntryType,
		Amount: req.Amount,
		Notes:  req.Notes,
		UserID: userID,
	})
	if err != nil {
		responses.ErrorJSONResponse(err, errorStatus(err), w, nil)
		return
	}
	responses.SuccessJSONResponse("cash entry added successfully", entry, http.StatusCreated, w)
}

// ListTripCashEntries: GET /finance/trip/{id}/cash-entries, oldest first.
func (h *DriverHandler) ListTripCashEntries(w http.ResponseWriter, r *http.Request) {
	tripID, err := parseIDParam(r, "id")
	if err != nil {
		responses.ErrorJSONResponse(errors.New("invalid trip id"), http.StatusBadRequest, w, nil)
		return
	}
	entries, err := h.service.ListTripCashEntries(r.Context(), tripID)
	if err != nil {
		responses.ErrorJSONResponse(err, errorStatus(err), w, nil)
		return
	}
	responses.SuccessJSONResponse("cash entries retrieved successfully", entries, http.StatusOK, w)
}

// ListFinanceAudit: GET /finance/audit?entity_type=trip_expense|fuel_log&entity_id=&trip_id=
func (h *DriverHandler) ListFinanceAudit(w http.ResponseWriter, r *http.Request) {
	params := dm_svc_db.ListFinanceAuditParams{EntityType: optionalText(r, "entity_type")}
	var err error
	if params.EntityID, err = optionalInt(r, "entity_id"); err == nil {
		params.TripID, err = optionalInt(r, "trip_id")
	}
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	rows, err := h.service.ListFinanceAudit(r.Context(), params)
	if err != nil {
		responses.ErrorJSONResponse(err, errorStatus(err), w, nil)
		return
	}
	responses.SuccessJSONResponse("audit log retrieved successfully", rows, http.StatusOK, w)
}
