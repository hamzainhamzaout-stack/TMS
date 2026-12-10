package driver

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Robotech-Org/driver-management/internal/config"
	"github.com/Robotech-Org/driver-management/internal/data/dm_svc_db"
	"github.com/Robotech-Org/driver-management/internal/domain"
	"github.com/google/uuid"
	"github.com/greatcloak/decimal"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

var (
	ErrDriverNotFound     = errors.New("driver not found")
	ErrDriverNotInactive  = errors.New("only inactive drivers can be permanently deleted")
	ErrDriverNotDeleted   = errors.New("this driver is not deleted (inactive), so there is nothing to restore")
	ErrDriverHasHistory   = errors.New("this driver has trips or ledger entries and cannot be permanently deleted")
	ErrCarNotFound        = errors.New("car not found")
	ErrCarInactive        = errors.New("this car is inactive")
	ErrCarNotInactive     = errors.New("only inactive cars can be permanently deleted")
	ErrCarHasHistory      = errors.New("this car has maintenance jobs or fuel logs and cannot be permanently deleted")
	ErrTripNotFound       = errors.New("trip not found")
	ErrInvalidTripStatus  = errors.New("status must be PLANNED, IN_TRANSIT, DELIVERED, COMPLETED or CANCELLED")
	ErrDriverBusy         = errors.New("this driver already has a PLANNED or IN_TRANSIT trip; deliver or cancel it first")
	ErrCarBusy            = errors.New("this car's driver has a PLANNED or IN_TRANSIT trip; deliver or cancel it first")
	ErrDriverHasCar       = errors.New("this driver already has a car; use the change-driver endpoint to move them")
	ErrTripReferenceTaken = errors.New("another trip already uses this reference")
	ErrTripNotPaid        = errors.New("trip cannot be completed until the client has paid the full quote")
	// Adjustments are not advance or settlement payments: they are corrected by
	// editing the trip's paid amount, which records a new adjustment.
	ErrNotAdvancePayment          = errors.New("transaction is not an advance payment")
	ErrNotSettlementPayment       = errors.New("transaction is not a settlement payment")
	ErrInvalidTripReference       = errors.New("reference must be at most 100 characters")
	ErrTripExpenseNotFound        = errors.New("trip expense not found")
	ErrFuelLogNotFound            = errors.New("fuel log not found")
	ErrInvalidFuelLog             = errors.New("invalid fuel log")
	ErrInvalidCostFilter          = errors.New("type must be fuel, trip or driver")
	ErrInvalidMaintenance         = errors.New("invalid maintenance")
	ErrMaintenanceNotFound        = errors.New("maintenance job not found")
	ErrMaintenanceOpen            = errors.New("this car already has an open maintenance job")
	ErrMaintenanceCompleted       = errors.New("maintenance job is already completed")
	ErrMaintenanceExpenseNotFound = errors.New("maintenance expense not found")
)

// MaintenanceJob is a maintenance log with its total cost and linked expenses.
type MaintenanceJob struct {
	dm_svc_db.GetMaintenanceJobRow
	Expenses []dm_svc_db.Transaction `json:"expenses"`
}

type DriverService struct {
	logger  *slog.Logger
	queries dm_svc_db.Queries
	cfg     config.Config
}

func NewDriverService(logger *slog.Logger, queries dm_svc_db.Queries, cfg config.Config) *DriverService {
	return &DriverService{
		logger:  logger,
		queries: queries,
		cfg:     cfg,
	}
}

func (s *DriverService) CreateDriver(ctx context.Context, driver *domain.Driver) (dm_svc_db.Driver, error) {
	s.logger.Info("Creating driver", "driver", driver)
	driverData, err := s.queries.CreateDriver(ctx, dm_svc_db.CreateDriverParams{
		FirstName:     driver.FirstName,
		LastName:      driver.LastName,
		PhoneNumber:   driver.PhoneNumber,
		LicenseNumber: driver.Licenses,
	})
	if err != nil {
		return dm_svc_db.Driver{}, errors.New("error creating driver")
	}
	return driverData, nil
}

func (s *DriverService) UpdateDriverStatus(ctx context.Context, driverID int32, req *domain.Driver) (dm_svc_db.Driver, error) {
	s.logger.Info("Updating driver status", "driver", req.LastName)
	existing, err := s.queries.GetDriverByID(ctx, driverID)
	if err != nil {
		return dm_svc_db.Driver{}, err
	}

	if req.FirstName != "" {
		existing.FirstName = req.FirstName
	}
	if req.LastName != "" {
		existing.LastName = req.LastName
	}
	if req.PhoneNumber != "" {
		existing.PhoneNumber = req.PhoneNumber
	}
	if req.Licenses != "" {
		existing.LicenseNumber = req.Licenses
	}
	if req.ProfilePictureUrl != nil {
		existing.ProfilePictureUrl = req.ProfilePictureUrl
	}

	return s.queries.UpdateDriver(ctx, dm_svc_db.UpdateDriverParams{
		ID:                existing.ID,
		FirstName:         existing.FirstName,
		LastName:          existing.LastName,
		PhoneNumber:       existing.PhoneNumber,
		LicenseNumber:     existing.LicenseNumber,
		ProfilePictureUrl: existing.ProfilePictureUrl,
	})
}

func (s *DriverService) ListDrivers(ctx context.Context) ([]dm_svc_db.Driver, error) {
	s.logger.Info("Listing drivers")
	return s.queries.ListDrivers(ctx)
}

func (s *DriverService) GetDriverDetail(ctx context.Context, driverID int32) (dm_svc_db.GetDriverDetailRow, error) {
	s.logger.Info("Getting driver detail", "driverID", driverID)

	driver, err := s.queries.GetDriverDetail(ctx, driverID)
	if errors.Is(err, pgx.ErrNoRows) {
		return dm_svc_db.GetDriverDetailRow{}, ErrDriverNotFound
	}
	if err != nil {
		return dm_svc_db.GetDriverDetailRow{}, err
	}

	return driver, nil
}

func (s *DriverService) DeleteDriver(ctx context.Context, driverID int32) error {
	s.logger.Info("Deleting driver", "driverID", driverID)
	return s.queries.DeleteDriver(ctx, driverID)
}

// PermanentlyDeleteDriver removes an inactive driver who has no trips or ledger
// entries. Those are refused because the database would delete them too.
// RestoreDriver undoes a soft delete: the driver becomes active again. Their old
// car is not given back; assign one with change-driver.
func (s *DriverService) RestoreDriver(ctx context.Context, driverID int32) (dm_svc_db.Driver, error) {
	s.logger.Info("Restoring driver", "driverID", driverID)
	driver, err := s.queries.RestoreDriver(ctx, driverID)
	if errors.Is(err, pgx.ErrNoRows) {
		if _, getErr := s.queries.GetDriverByID(ctx, driverID); errors.Is(getErr, pgx.ErrNoRows) {
			return dm_svc_db.Driver{}, ErrDriverNotFound
		} else if getErr != nil {
			return dm_svc_db.Driver{}, fmt.Errorf("failed to get driver: %w", getErr)
		}
		return dm_svc_db.Driver{}, ErrDriverNotDeleted
	}
	if err != nil {
		return dm_svc_db.Driver{}, fmt.Errorf("failed to restore driver: %w", err)
	}
	return driver, nil
}

func (s *DriverService) PermanentlyDeleteDriver(ctx context.Context, driverID int32) error {
	tx, err := s.cfg.DB.Begin(ctx)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback(ctx)
	qtx := s.queries.WithTx(tx)

	// Lock before checking, so a trip added in between cannot be deleted too.
	status, err := qtx.LockDriver(ctx, driverID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrDriverNotFound
	}
	if err != nil {
		return fmt.Errorf("failed to lock driver: %w", err)
	}
	if status != "inactive" {
		return ErrDriverNotInactive
	}
	hasHistory, err := qtx.DriverHasHistory(ctx, driverID)
	if err != nil {
		return fmt.Errorf("failed to check driver history: %w", err)
	}
	if hasHistory {
		return ErrDriverHasHistory
	}

	if err := qtx.PermanentlyDeleteDriver(ctx, driverID); err != nil {
		return fmt.Errorf("failed to permanently delete driver: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}
	return nil
}

func (s *DriverService) GetDriverLedger(ctx context.Context, driverID int32) ([]dm_svc_db.DriverLedger, error) {
	s.logger.Info("Getting driver ledger", "driverID", driverID)
	return s.queries.GetDriverLedger(ctx, driverID)
}

func (s *DriverService) AddPayrollService(ctx context.Context, driverID int32, req *domain.DriverLedger) error {
	s.logger.Info("Adding payroll", "driverID", driverID)
	_, err := s.queries.DriverLedger(ctx, dm_svc_db.DriverLedgerParams{
		DriverID:      driverID,
		EntryType:     req.EntryType,
		Amount:        req.Amount,
		RelatedTripID: nil,
		Notes:         &req.Notes,
	})
	if err != nil {
		return err
	}

	txnData, err := s.queries.CreateTransaction(ctx, dm_svc_db.CreateTransactionParams{
		Category: dm_svc_db.TransactionCategoryEXPENSEDRIVERPAYROLL,
		Amount:   req.Amount,
	})
	if err != nil {
		return err
	}
	s.logger.Info("Transaction created", "txnID", txnData.ID)
	return nil
}

func (s *DriverService) ListCars(ctx context.Context) ([]dm_svc_db.Car, error) {
	s.logger.Info("Listing cars")
	return s.queries.ListCars(ctx)
}

func (s *DriverService) CreateCar(ctx context.Context, car *dm_svc_db.Car) (dm_svc_db.Car, error) {
	s.logger.Info("Creating car", "car", car)
	created, err := s.createCar(ctx, car)
	if isOneCarPerDriverViolation(err) {
		return dm_svc_db.Car{}, ErrDriverHasCar
	}
	return created, err
}

func (s *DriverService) createCar(ctx context.Context, car *dm_svc_db.Car) (dm_svc_db.Car, error) {
	available := "available"
	inUse := "in_use"
	switch car.CurrentDriverID {
	case nil:
		return s.queries.CreateCar(ctx, dm_svc_db.CreateCarParams{
			Make:         car.Make,
			Model:        car.Model,
			Year:         car.Year,
			Color:        car.Color,
			LicensePlate: car.LicensePlate,
			Vin:          car.Vin,
			FuelType:     car.FuelType,
			Transmission: car.Transmission,
			Mileage:      car.Mileage,
			Status:       &available,
		})
	default:
		return s.queries.CreateCar(ctx, dm_svc_db.CreateCarParams{
			CurrentDriverID: car.CurrentDriverID,
			Make:            car.Make,
			Model:           car.Model,
			Year:            car.Year,
			Color:           car.Color,
			LicensePlate:    car.LicensePlate,
			Vin:             car.Vin,
			FuelType:        car.FuelType,
			Transmission:    car.Transmission,
			Mileage:         car.Mileage,
			Status:          &inUse,
		})
	}
}

//	func (s *DriverService) UpdateCar(ctx context.Context, car *dm_svc_db.Car) (dm_svc_db.Car, error) {
//		s.logger.Info("Updating car", "car", car)
//		carOld, err := s.queries.GetCarByID(ctx, car.ID)
//		if err != nil {
//			return dm_svc_db.Car{}, err
//		}
//		if carOld.CurrentDriverID != car.CurrentDriverID{
//		}
//		car.LicensePlate = car.LicensePlate
//		car.Make = car.Make
//		car.Model = car.Model
//		car.Year = car.Year
//		car.Color = car.Color
//		car.Vin = car.Vin
//		car.FuelType = car.FuelType
//		car.Transmission = car.Transmission
//		car.Mileage = car.Mileage
//		car.Status = car.Status
//		return s.queries.UpdateCar(ctx, dm_svc_db.UpdateCarParams{
//			ID:           car.ID,
//			Make:         car.Make,
//			Model:        car.Model,
//			Year:         car.Year,
//			Color:        car.Color,
//			LicensePlate: car.LicensePlate,
//			Vin:          car.Vin,
//			FuelType:     car.FuelType,
//			Transmission: car.Transmission,
//			Mileage:      car.Mileage,
//			Status:       car.Status,
//		})
//	}
func (s *DriverService) UpdateCar(ctx context.Context, car *dm_svc_db.Car) (dm_svc_db.Car, error) {
	s.logger.Info("Updating car", "car_id", car.ID)

	// Fetch current car for comparison (especially driver changes)
	oldCar, err := s.queries.GetCarByID(ctx, car.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return dm_svc_db.Car{}, ErrCarNotFound
	}
	if err != nil {
		return dm_svc_db.Car{}, fmt.Errorf("failed to get car: %w", err)
	}

	// Detect driver change (oldCar.CurrentDriverID is sql.NullInt32)
	if oldCar.CurrentDriverID != nil {
		if car.CurrentDriverID == nil {
			s.logger.Info("Car driver removed", "car_id", car.ID, "old_driver", oldCar.CurrentDriverID)
		} else if oldCar.CurrentDriverID != car.CurrentDriverID {
			s.logger.Info("Car reassigned",
				"car_id", car.ID,
				"from_driver", oldCar.CurrentDriverID,
				"to_driver", *car.CurrentDriverID,
			)
		}
	} else if car.CurrentDriverID != nil {
		s.logger.Info("Car assigned to driver", "car_id", car.ID, "new_driver", *car.CurrentDriverID)
	}

	if car.CurrentDriverID != nil {
		if err := s.checkCarReassign(ctx, oldCar, *car.CurrentDriverID); err != nil {
			return dm_svc_db.Car{}, err
		}
	}

	// Perform partial update — only non-nil fields from input will be updated
	updatedCar, err := s.queries.UpdateCarPartial(ctx, dm_svc_db.UpdateCarPartialParams{
		ID:              car.ID,
		CurrentDriverID: car.CurrentDriverID, // *int32 → *int32
		LicensePlate:    nilIfEmpty(car.LicensePlate),
		Make:            nilIfEmpty(car.Make),
		Model:           nilIfEmpty(car.Model),
		Year:            car.Year,
		Color:           car.Color,
		Vin:             car.Vin,
		FuelType:        car.FuelType,
		Transmission:    car.Transmission,
		Mileage:         car.Mileage,
		Status:          car.Status,
	})
	if isOneCarPerDriverViolation(err) {
		return dm_svc_db.Car{}, ErrDriverHasCar
	}
	if err != nil {
		return dm_svc_db.Car{}, fmt.Errorf("failed to update car: %w", err)
	}

	return updatedCar, nil
}

// nilIfEmpty turns a missing (empty) string into nil, so a partial update keeps
// the saved value. Used for NOT NULL text columns where "" is never valid.
func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func nullString(s string) sql.NullString {
	return sql.NullString{String: s, Valid: s != ""}
}

func (s *DriverService) UpdateCarStatus(ctx context.Context, carID int32, carStatus domain.CarStatus) (dm_svc_db.Car, error) {
	s.logger.Info("Updating car status", "carStatus", carStatus)
	status := &carStatus
	return s.queries.UpdateCarStatus(ctx, dm_svc_db.UpdateCarStatusParams{
		ID:     carID,
		Status: (*string)(status),
	})
}

func (s *DriverService) DeleteCar(ctx context.Context, carID int32) error {
	s.logger.Info("Deleting car", "carID", carID)
	return s.queries.DeleteCar(ctx, carID)
}

// PermanentlyDeleteCar removes an inactive car that has no maintenance jobs.
func (s *DriverService) PermanentlyDeleteCar(ctx context.Context, carID int32) error {
	tx, err := s.cfg.DB.Begin(ctx)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback(ctx)
	qtx := s.queries.WithTx(tx)

	// RegisterMaintenanceService takes the same lock before it adds a job.
	status, err := qtx.LockCar(ctx, carID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrCarNotFound
	}
	if err != nil {
		return fmt.Errorf("failed to lock car: %w", err)
	}
	if status == nil || *status != string(domain.Inactive) {
		return ErrCarNotInactive
	}
	hasMaintenance, err := qtx.CarHasMaintenance(ctx, carID)
	if err != nil {
		return fmt.Errorf("failed to check car maintenance: %w", err)
	}
	if hasMaintenance {
		return ErrCarHasHistory
	}

	if err := qtx.PermanentlyDeleteCar(ctx, carID); err != nil {
		return fmt.Errorf("failed to permanently delete car: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}
	return nil
}

// isOpenTrip reports whether a trip with this status keeps its driver and car busy.
func isOpenTrip(status dm_svc_db.NullTripStatus) bool {
	return status.Valid && (status.TripStatus == dm_svc_db.TripStatusPLANNED ||
		status.TripStatus == dm_svc_db.TripStatusINTRANSIT)
}

// checkDriverFree returns ErrDriverBusy if the driver has an open trip other than exceptTripID.
func (s *DriverService) checkDriverFree(ctx context.Context, driverID, exceptTripID int32) error {
	busy, err := s.queries.DriverHasOpenTrip(ctx, dm_svc_db.DriverHasOpenTripParams{
		DriverID:     driverID,
		ExceptTripID: exceptTripID,
	})
	if err != nil {
		return fmt.Errorf("failed to check driver trips: %w", err)
	}
	if busy {
		return ErrDriverBusy
	}
	return nil
}

// checkCarReassign blocks moving a car between drivers while either driver has an open trip.
func (s *DriverService) checkCarReassign(ctx context.Context, car dm_svc_db.Car, newDriverID int32) error {
	if car.CurrentDriverID != nil && *car.CurrentDriverID == newDriverID {
		return nil
	}
	// The car is on a trip while its current driver has an open trip.
	if car.CurrentDriverID != nil {
		if err := s.checkDriverFree(ctx, *car.CurrentDriverID, 0); err != nil {
			if errors.Is(err, ErrDriverBusy) {
				return ErrCarBusy
			}
			return err
		}
	}
	// The new driver is on a trip with their current car.
	return s.checkDriverFree(ctx, newDriverID, 0)
}

// isUniqueViolation reports whether err comes from the named unique index or constraint.
func isUniqueViolation(err error, name string) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == name
}

// isOneCarPerDriverViolation reports whether err comes from the cars_one_car_per_driver index.
func isOneCarPerDriverViolation(err error) bool {
	return isUniqueViolation(err, "cars_one_car_per_driver")
}

// normalizeReference trims a trip reference; an empty one becomes nil (not set).
func normalizeReference(ref *string) (*string, error) {
	if ref == nil {
		return nil, nil
	}
	trimmed := strings.TrimSpace(*ref)
	if trimmed == "" {
		return nil, nil
	}
	if utf8.RuneCountInString(trimmed) > 100 {
		return nil, ErrInvalidTripReference
	}
	return &trimmed, nil
}

// ChangeCarDriver gives the car to driverID. A driver has one car, so they are
// taken off their previous car, which goes back to available.
func (s *DriverService) ChangeCarDriver(ctx context.Context, driverID int32, carID int32) error {
	s.logger.Info("Changing car driver", "driverID", driverID)
	tx, err := s.cfg.DB.Begin(ctx)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback(ctx)
	qtx := s.queries.WithTx(tx)

	car, err := qtx.GetCarByID(ctx, carID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrCarNotFound
	}
	if err != nil {
		return fmt.Errorf("failed to get car: %w", err)
	}
	if err := s.checkCarReassign(ctx, car, driverID); err != nil {
		return err
	}
	if err := qtx.ReleaseDriverFromOtherCars(ctx, dm_svc_db.ReleaseDriverFromOtherCarsParams{
		DriverID: &driverID,
		CarID:    carID,
	}); err != nil {
		return fmt.Errorf("failed to release driver's previous car: %w", err)
	}
	if err := qtx.ChangeCarDriver(ctx, dm_svc_db.ChangeCarDriverParams{
		CurrentDriverID: &driverID,
		ID:              carID,
	}); err != nil {
		if isOneCarPerDriverViolation(err) {
			return ErrDriverHasCar
		}
		return fmt.Errorf("failed to change car driver: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}
	return nil
}

// CreateTrip creates the trip and, if allowance is more than 0, records it as
// the trip's first allowance entry, made by userID.
func (s *DriverService) CreateTrip(ctx context.Context, trip dm_svc_db.CreateTripParams, allowance float64, userID uuid.UUID) (int32, error) {
	s.logger.Info("Creating trip", "trip", trip, "allowance", allowance)
	ref, err := normalizeReference(trip.Reference)
	if err != nil {
		return 0, err
	}
	trip.Reference = ref
	if err := s.checkDriverFree(ctx, trip.DriverID, 0); err != nil {
		return 0, err
	}
	var tripReturning dm_svc_db.Trip
	err = s.inTx(ctx, func(q *dm_svc_db.Queries) error {
		var err error
		tripReturning, err = q.CreateTrip(ctx, trip)
		if isUniqueViolation(err, "trip_reference_unique") {
			return ErrTripReferenceTaken
		}
		if err != nil {
			return fmt.Errorf("failed to create trip: %w", err)
		}
		if allowance == 0 {
			return nil
		}
		_, err = addTripCashEntry(ctx, q, CashEntryInput{
			TripID: tripReturning.ID,
			Type:   dm_svc_db.TripCashTypeALLOWANCE,
			Amount: allowance,
			Notes:  "Initial allowance",
			UserID: userID,
		})
		return err
	})
	if err != nil {
		return 0, err
	}

	// for _, expense := range trip.ExpenseIDs {
	// 	if err := s.queries.AddExpensesToTrip(ctx, dm_svc_db.AddExpensesToTripParams{
	// 		TripID:     tripReturning.ID,
	// 		ExpensesID: expense,
	// 	}); err != nil {
	// 		return fmt.Errorf("failed to add expense: %w", err)
	// 	}
	// }

	// The driver allowance is not a cost, so no expense transaction is made for
	// it; it is recorded in trip_cash_entries instead.
	s.logger.Info("Successfully created", "trip", tripReturning)
	return tripReturning.ID, nil
}

func (s *DriverService) ListTrips(ctx context.Context) ([]dm_svc_db.GetTripsRow, error) {
	s.logger.Info("Listing trips")
	return s.queries.GetTrips(ctx)
}

// UpdateTrip edits the trip. A non-nil allowance is the new allowance total: the
// difference from the current total is recorded as an entry made by userID.
func (s *DriverService) UpdateTrip(ctx context.Context, trip *dm_svc_db.UpdateTripParams, allowance *float64, userID uuid.UUID) (dm_svc_db.Trip, error) {
	s.logger.Info("Updating trip", "trip", trip)
	ref, err := normalizeReference(trip.Reference)
	if err != nil {
		return dm_svc_db.Trip{}, err
	}
	trip.Reference = ref
	current, err := s.queries.GetTripDetail(ctx, trip.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return dm_svc_db.Trip{}, ErrTripNotFound
	}
	if err != nil {
		return dm_svc_db.Trip{}, fmt.Errorf("failed to get trip: %w", err)
	}
	// Moving an open trip to another driver: that driver must be free.
	if trip.DriverID != current.DriverID && isOpenTrip(current.Status) {
		if err := s.checkDriverFree(ctx, trip.DriverID, trip.ID); err != nil {
			return dm_svc_db.Trip{}, err
		}
	}
	var updated dm_svc_db.Trip
	err = s.inTx(ctx, func(q *dm_svc_db.Queries) error {
		if allowance != nil {
			if err := setTripCashTotal(ctx, q, trip.ID, dm_svc_db.TripCashTypeALLOWANCE, *allowance, userID); err != nil {
				return err
			}
		}
		// A new paid amount is recorded as an income entry for the difference,
		// so paid_amount stays equal to the sum of income transactions.
		if trip.PaidAmount.Valid && !trip.PaidAmount.Decimal.Equal(current.PaidAmount.Decimal) {
			diff, _ := trip.PaidAmount.Decimal.Sub(current.PaidAmount.Decimal).Float64()
			note := fmt.Sprintf("Paid amount set to %s in a trip edit (was %s)",
				trip.PaidAmount.Decimal.String(), current.PaidAmount.Decimal.String())
			if _, err := q.CreateTransaction(ctx, dm_svc_db.CreateTransactionParams{
				TripID:          &trip.ID,
				Amount:          diff,
				Category:        dm_svc_db.TransactionCategoryINCOMEADJUSTMENT,
				PaymentMethod:   "ADJUSTMENT",
				HandledBy:       userRef(userID),
				Notes:           &note,
				TransactionDate: pgtype.Timestamp{Time: time.Now(), Valid: true},
			}); err != nil {
				return fmt.Errorf("failed to record paid amount change: %w", err)
			}
		}
		var err error
		updated, err = q.UpdateTrip(ctx, *trip)
		if isUniqueViolation(err, "trip_reference_unique") {
			return ErrTripReferenceTaken
		}
		return err
	})
	return updated, err
}

// ChangeTripStatus sets the trip's status. Any status can change to any other,
// but reopening a trip (PLANNED or IN_TRANSIT) needs its driver to be free.
func (s *DriverService) ChangeTripStatus(ctx context.Context, tripID int32, status dm_svc_db.TripStatus) (dm_svc_db.Trip, error) {
	if !status.Valid() {
		return dm_svc_db.Trip{}, ErrInvalidTripStatus
	}
	if status == dm_svc_db.TripStatusCOMPLETED {
		return s.completeTrip(ctx, tripID)
	}
	if isOpenTrip(dm_svc_db.NullTripStatus{TripStatus: status, Valid: true}) {
		current, err := s.queries.GetTripDetail(ctx, tripID)
		if errors.Is(err, pgx.ErrNoRows) {
			return dm_svc_db.Trip{}, ErrTripNotFound
		}
		if err != nil {
			return dm_svc_db.Trip{}, fmt.Errorf("failed to get trip: %w", err)
		}
		if err := s.checkDriverFree(ctx, current.DriverID, tripID); err != nil {
			return dm_svc_db.Trip{}, err
		}
	}
	trip, err := s.queries.UpdateTripState(ctx, dm_svc_db.UpdateTripStateParams{
		ID:     tripID,
		Status: dm_svc_db.NullTripStatus{TripStatus: status, Valid: true},
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return dm_svc_db.Trip{}, ErrTripNotFound
	}
	if err != nil {
		return dm_svc_db.Trip{}, fmt.Errorf("failed to update trip status: %w", err)
	}
	return trip, nil
}

// completeTrip marks the trip COMPLETED. The payment check runs inside the
// UPDATE, so a payment edited at the same moment cannot slip past it.
func (s *DriverService) completeTrip(ctx context.Context, tripID int32) (dm_svc_db.Trip, error) {
	trip, err := s.queries.CompleteTrip(ctx, tripID)
	if err == nil {
		return trip, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return dm_svc_db.Trip{}, fmt.Errorf("failed to complete trip: %w", err)
	}
	// No row changed: the trip is missing, deleted, or not fully paid.
	current, err := s.queries.GetTripDetail(ctx, tripID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && !current.Isactive) {
		return dm_svc_db.Trip{}, ErrTripNotFound
	}
	if err != nil {
		return dm_svc_db.Trip{}, fmt.Errorf("failed to get trip: %w", err)
	}
	owed := current.TotalQuote.Decimal.Sub(current.PaidAmount.Decimal)
	return dm_svc_db.Trip{}, fmt.Errorf("%w: %s still owed", ErrTripNotPaid, owed.String())
}

func (s *DriverService) DeleteTrip(ctx context.Context, tripID int32) error {
	s.logger.Info("Deleting trip", "tripID", tripID)
	return s.queries.DeleteTrip(ctx, tripID)
}

func (s *DriverService) ChangeTripDriver(ctx context.Context, changeDriver *dm_svc_db.UpdateTripDriverParams) (dm_svc_db.Trip, error) {
	s.logger.Info("Changing trip driver", "changeDriver", changeDriver)
	return s.queries.UpdateTripDriver(ctx, *changeDriver)
}

func (s *DriverService) GetTripDetailService(ctx context.Context, tripID int32) (dm_svc_db.GetTripDetailRow, error) {
	s.logger.Info("Getting trip detail", "tripID", tripID)
	return s.queries.GetTripDetail(ctx, tripID)
}

// ListTripExpenses returns a trip's expense entries, only those of one expense
// type when expenseID is not 0.
func (s *DriverService) ListTripExpenses(ctx context.Context, tripID, expenseID int32) ([]dm_svc_db.ListTripExpensesRow, error) {
	exists, err := s.queries.TripExists(ctx, tripID)
	if err != nil {
		return nil, fmt.Errorf("failed to check trip: %w", err)
	}
	if !exists {
		return nil, ErrTripNotFound
	}
	return s.queries.ListTripExpenses(ctx, dm_svc_db.ListTripExpensesParams{
		TripID:    tripID,
		ExpenseID: expenseID,
	})
}

func (s *DriverService) UploadReceiptService(ctx context.Context, tripID int32, receiptURL string) error {
	// TODO: Implement image upload to a cloud storage provider like Cloudinary or S3.
	// The `receiptURL` parameter will be the URL returned by the storage provider.

	return s.queries.UpdateTripReceiptURL(ctx, dm_svc_db.UpdateTripReceiptURLParams{
		ID:         tripID,
		ReceiptUrl: &receiptURL,
	})
}

func (s *DriverService) GetExpenseTypesService(ctx context.Context) ([]dm_svc_db.Expense, error) {
	s.logger.Info("Getting expense types")
	return s.queries.GetExpenseTypes(ctx)
}

func (s *DriverService) CreateExpenseService(ctx context.Context, name string) (dm_svc_db.Expense, error) {
	s.logger.Info("Creating expense", "expense", name)
	return s.queries.CreateExpenseType(ctx, name)
}

func (s *DriverService) UpdateExpenseService(ctx context.Context, expenseID int32, name string) (dm_svc_db.Expense, error) {
	s.logger.Info("Updating expense", "expenseID", expenseID, "name", name)
	return s.queries.UpdateExpenseType(ctx, dm_svc_db.UpdateExpenseTypeParams{
		ID:   expenseID,
		Name: name,
	})
}

func (s *DriverService) DeleteExpenseService(ctx context.Context, expenseID int32) error {
	s.logger.Info("Deleting expense", "expenseID", expenseID)
	return s.queries.DeleteExpenseType(ctx, expenseID)
}

func (s *DriverService) GetStatsService(ctx context.Context) (dm_svc_db.GetDashboardCountsRow, error) {
	s.logger.Info("Getting stats")
	return s.queries.GetDashboardCounts(ctx)
}

func (s *DriverService) CreateTripExpenseService(
	ctx context.Context,
	tripExpense domain.TripExpense,
	userID uuid.UUID,
) (dm_svc_db.TripExpense, error) {
	var tripExpenseData dm_svc_db.TripExpense
	err := s.inTx(ctx, func(q *dm_svc_db.Queries) error {
		var err error
		tripExpenseData, err = createTripExpense(ctx, q, tripExpense)
		if err != nil {
			return err
		}
		return addAudit(ctx, q, auditTripExpense, tripExpenseData.ID, &tripExpenseData.TripID, "CREATE", nil, tripExpenseData, userRef(userID))
	})
	return tripExpenseData, err
}

func createTripExpense(ctx context.Context, q *dm_svc_db.Queries, tripExpense domain.TripExpense) (dm_svc_db.TripExpense, error) {
	tripExpenseData, err := q.CreateTripExpense(ctx, dm_svc_db.CreateTripExpenseParams{
		TripID:     int32(tripExpense.TripID),
		ExpensesID: int32(tripExpense.ExpenseID),
		Cost:       tripExpense.Cost, // float64 now matches generated type
		ReceiptUrl: &tripExpense.ImageURL,
		Remark:     &tripExpense.Remark,
		TransactionDate: pgtype.Date{
			Time:  time.Time(tripExpense.TransactionDate),
			Valid: true,
		},
	})
	if err != nil {
		return dm_svc_db.TripExpense{}, err
	}

	return tripExpenseData, nil
}

func (s *DriverService) RegisterAdvancePaymentService(ctx context.Context, transaction domain.Transaction, userID string) (dm_svc_db.Transaction, error) {
	userUUID, _ := uuid.Parse(userID)
	tripID := int32(transaction.TripID)
	// The income entry and the trip's paid_amount are saved together, so they
	// can't drift apart.
	var txRecord dm_svc_db.Transaction
	err := s.inTx(ctx, func(q *dm_svc_db.Queries) error {
		var err error
		txRecord, err = q.CreateTransaction(ctx, dm_svc_db.CreateTransactionParams{
			TripID:        &tripID,
			Amount:        transaction.Amount,
			Category:      dm_svc_db.TransactionCategoryINCOMEDEPOSIT,
			PaymentMethod: transaction.Method,
			HandledBy: pgtype.UUID{
				Bytes: userUUID,
				Valid: true,
			},
			HandlerName: &transaction.ReceiverName,
			Notes:       &transaction.Notes,
			TransactionDate: pgtype.Timestamp{
				Time:  time.Time(transaction.TransactionDate),
				Valid: true,
			},
		})
		if err != nil {
			return err
		}
		err = q.UpdateTripPaymentState(ctx, dm_svc_db.UpdateTripPaymentStateParams{
			ID: tripID,
			PaidAmount: decimal.NullDecimal{
				Decimal: decimal.NewFromFloat(transaction.Amount),
				Valid:   true,
			},
		})
		if err != nil {
			return fmt.Errorf("failed to update trip status: %w", err)
		}
		return nil
	})
	if err != nil {
		return dm_svc_db.Transaction{}, err
	}
	return txRecord, nil
}

func (s *DriverService) RegisterFinalPaymentService(ctx context.Context, transaction domain.Transaction, userID string) (dm_svc_db.Transaction, error) {
	userUUID, _ := uuid.Parse(userID)
	tripID := int32(transaction.TripID)
	tx, err := s.cfg.DB.Begin(ctx)
	if err != nil {
		return dm_svc_db.Transaction{}, fmt.Errorf("failed to begin transaction: %v", err)
	}
	defer tx.Rollback(ctx)

	qtx := s.queries.WithTx(tx)

	txRecord, err := qtx.CreateTransaction(ctx, dm_svc_db.CreateTransactionParams{
		TripID:        &tripID,
		Amount:        transaction.Amount,
		Category:      dm_svc_db.TransactionCategoryINCOMEFINAL,
		PaymentMethod: transaction.Method,
		HandledBy: pgtype.UUID{
			Bytes: userUUID,
			Valid: true,
		},
		HandlerName: &transaction.ReceiverName,
		Notes:       &transaction.Notes,
		TransactionDate: pgtype.Timestamp{
			Time:  time.Time(transaction.TransactionDate),
			Valid: true,
		},
	})
	if err != nil {
		return dm_svc_db.Transaction{}, err
	}

	paidAmountDecimal := decimal.NewFromFloat(transaction.Amount)

	err = qtx.UpdateTripPaymentState(ctx, dm_svc_db.UpdateTripPaymentStateParams{
		ID: tripID,
		PaidAmount: decimal.NullDecimal{
			Decimal: paidAmountDecimal,
			Valid:   true,
		},
	})
	if err != nil {
		return dm_svc_db.Transaction{}, fmt.Errorf("failed to update trip payment status: %v", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return dm_svc_db.Transaction{}, fmt.Errorf("failed to commit transaction: %v", err)
	}

	return txRecord, nil
}

func (s *DriverService) UpdateAdvancePaymentService(ctx context.Context, transactionID int32, updated domain.Transaction, userID string) (dm_svc_db.Transaction, error) {
	oldTx, err := s.queries.GetTransaction(ctx, transactionID)
	if err != nil {
		return dm_svc_db.Transaction{}, fmt.Errorf("failed to get transaction: %w", err)
	}
	if oldTx.Category != dm_svc_db.TransactionCategoryINCOMEDEPOSIT {
		return dm_svc_db.Transaction{}, ErrNotAdvancePayment
	}
	oldAmount := oldTx.Amount

	updateParams := dm_svc_db.UpdateTransactionParams{
		ID:            transactionID,
		Amount:        updated.Amount,
		PaymentMethod: updated.Method,
		Notes:         &updated.Notes,
		TransactionDate: pgtype.Timestamp{
			Time:  time.Time(updated.TransactionDate),
			Valid: true,
		},
	}
	updatedTx, err := s.queries.UpdateTransaction(ctx, updateParams)
	if err != nil {
		return dm_svc_db.Transaction{}, fmt.Errorf("failed to update transaction: %w", err)
	}

	delta := updated.Amount - oldAmount

	if oldTx.TripID == nil {
		return updatedTx, nil
	}
	tripID := *oldTx.TripID

	err = s.queries.UpdateTripPaymentState(ctx, dm_svc_db.UpdateTripPaymentStateParams{
		ID: tripID,
		PaidAmount: decimal.NullDecimal{
			Decimal: decimal.NewFromFloat(delta),
			Valid:   true,
		},
	})
	if err != nil {
		return dm_svc_db.Transaction{}, fmt.Errorf("failed to update trip paid amount: %w", err)
	}

	return updatedTx, nil
}

func (s *DriverService) UpdateSettlementPaymentService(ctx context.Context, transactionID int32, updated domain.Transaction, userID string) (dm_svc_db.Transaction, error) {
	oldTx, err := s.queries.GetTransaction(ctx, transactionID)
	if err != nil {
		return dm_svc_db.Transaction{}, fmt.Errorf("failed to get transaction: %w", err)
	}
	if oldTx.Category != dm_svc_db.TransactionCategoryINCOMEFINAL {
		return dm_svc_db.Transaction{}, ErrNotSettlementPayment
	}
	oldAmount := oldTx.Amount

	updateParams := dm_svc_db.UpdateTransactionParams{
		ID:            transactionID,
		Amount:        updated.Amount,
		PaymentMethod: updated.Method,
		Notes:         &updated.Notes,
		TransactionDate: pgtype.Timestamp{
			Time:  time.Time(updated.TransactionDate),
			Valid: true,
		},
	}
	updatedTx, err := s.queries.UpdateTransaction(ctx, updateParams)
	if err != nil {
		return dm_svc_db.Transaction{}, fmt.Errorf("failed to update transaction: %w", err)
	}

	delta := updated.Amount - oldAmount

	if oldTx.TripID == nil {
		return updatedTx, nil
	}
	tripID := *oldTx.TripID

	err = s.queries.UpdateTripPaymentState(ctx, dm_svc_db.UpdateTripPaymentStateParams{
		ID: tripID,
		PaidAmount: decimal.NullDecimal{
			Decimal: decimal.NewFromFloat(delta),
			Valid:   true,
		},
	})
	if err != nil {
		return dm_svc_db.Transaction{}, fmt.Errorf("failed to update trip paid amount: %w", err)
	}

	return updatedTx, nil
}

// RegisterMaintenanceService starts a maintenance job and puts the car in maintenance.
func (s *DriverService) RegisterMaintenanceService(ctx context.Context, maintenance domain.MaintenanceAddition, userID uuid.UUID) (MaintenanceJob, error) {
	var maintenanceType dm_svc_db.MaintenanceType
	switch maintenance.Type {
	case "CORRECTIVE":
		maintenanceType = dm_svc_db.MaintenanceTypeCORRECTIVE
	case "PREVENTIVE":
		maintenanceType = dm_svc_db.MaintenanceTypePREVENTIVE
	default:
		return MaintenanceJob{}, fmt.Errorf("%w: type must be PREVENTIVE or CORRECTIVE", ErrInvalidMaintenance)
	}
	name := strings.TrimSpace(maintenance.Name)
	if name == "" || utf8.RuneCountInString(name) > 50 {
		return MaintenanceJob{}, fmt.Errorf("%w: name must be 1 to 50 characters", ErrInvalidMaintenance)
	}
	if maintenance.Cost < 0 {
		return MaintenanceJob{}, fmt.Errorf("%w: cost cannot be negative", ErrInvalidMaintenance)
	}

	tx, err := s.cfg.DB.Begin(ctx)
	if err != nil {
		return MaintenanceJob{}, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback(ctx)
	qtx := s.queries.WithTx(tx)

	currentStatus, err := qtx.LockCar(ctx, maintenance.CarID)
	if errors.Is(err, pgx.ErrNoRows) {
		return MaintenanceJob{}, ErrCarNotFound
	}
	if err != nil {
		return MaintenanceJob{}, fmt.Errorf("failed to lock car: %w", err)
	}
	// Otherwise, completing the job would make a deleted car available again.
	if currentStatus != nil && *currentStatus == string(domain.Inactive) {
		return MaintenanceJob{}, ErrCarInactive
	}

	status := string(domain.Maintenance)
	_, err = qtx.UpdateCarStatus(ctx, dm_svc_db.UpdateCarStatusParams{
		ID:     maintenance.CarID,
		Status: &status,
	})
	if err != nil {
		return MaintenanceJob{}, fmt.Errorf("failed to update car status: %w", err)
	}

	// Cost stays 0: the job's total comes from its linked expenses.
	created, err := qtx.CreateMaintenance(ctx, dm_svc_db.CreateMaintenanceParams{
		CarID:           maintenance.CarID,
		MaintenanceType: maintenanceType,
		MaintenanceName: name,
		Description:     maintenance.Description,
	})
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.ConstraintName == "one_open_maintenance_per_car" {
			return MaintenanceJob{}, ErrMaintenanceOpen
		}
		return MaintenanceJob{}, fmt.Errorf("failed to create maintenance record: %w", err)
	}

	if maintenance.Cost > 0 {
		err = addMaintenanceExpense(ctx, qtx, created.ID, domain.MaintenanceExpense{
			Amount: maintenance.Cost,
			Notes:  "Initial maintenance cost",
		}, userID)
		if err != nil {
			return MaintenanceJob{}, err
		}
	}

	job, err := getMaintenanceJob(ctx, qtx, created.ID)
	if err != nil {
		return MaintenanceJob{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return MaintenanceJob{}, fmt.Errorf("failed to commit transaction: %w", err)
	}
	return job, nil
}

// UpdateMaintenanceService adds an expense, completes the job, or does both.
// Expenses can still be added to a completed job, because bills can arrive late.
func (s *DriverService) UpdateMaintenanceService(ctx context.Context, jobID int32, update domain.MaintenanceUpdate, userID uuid.UUID) (MaintenanceJob, error) {
	if update.Expense == nil && !update.Complete {
		return MaintenanceJob{}, fmt.Errorf("%w: send an expense, complete: true, or both", ErrInvalidMaintenance)
	}
	if update.Expense != nil {
		if update.Expense.Amount <= 0 {
			return MaintenanceJob{}, fmt.Errorf("%w: expense amount must be greater than 0", ErrInvalidMaintenance)
		}
		if utf8.RuneCountInString(update.Expense.Method) > 50 {
			return MaintenanceJob{}, fmt.Errorf("%w: expense method must be at most 50 characters", ErrInvalidMaintenance)
		}
	}

	tx, err := s.cfg.DB.Begin(ctx)
	if err != nil {
		return MaintenanceJob{}, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback(ctx)
	qtx := s.queries.WithTx(tx)

	job, err := qtx.GetMaintenanceJob(ctx, jobID)
	if errors.Is(err, pgx.ErrNoRows) {
		return MaintenanceJob{}, ErrMaintenanceNotFound
	}
	if err != nil {
		return MaintenanceJob{}, fmt.Errorf("failed to get maintenance job: %w", err)
	}

	if update.Expense != nil {
		if err := addMaintenanceExpense(ctx, qtx, jobID, *update.Expense, userID); err != nil {
			return MaintenanceJob{}, err
		}
	}

	if update.Complete {
		// Update the car before the job, in the same order as
		// RegisterMaintenanceService, to avoid a deadlock between the two.
		if err := qtx.ReleaseCarFromMaintenance(ctx, job.CarID); err != nil {
			return MaintenanceJob{}, fmt.Errorf("failed to update car status: %w", err)
		}
		completed, err := qtx.CompleteMaintenanceJob(ctx, jobID)
		if err != nil {
			return MaintenanceJob{}, fmt.Errorf("failed to complete maintenance job: %w", err)
		}
		if completed == 0 {
			return MaintenanceJob{}, ErrMaintenanceCompleted
		}
	}

	updated, err := getMaintenanceJob(ctx, qtx, jobID)
	if err != nil {
		return MaintenanceJob{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return MaintenanceJob{}, fmt.Errorf("failed to commit transaction: %w", err)
	}
	return updated, nil
}

// UpdateMaintenanceExpenseService corrects an expense on an open or completed job.
func (s *DriverService) UpdateMaintenanceExpenseService(ctx context.Context, jobID, expenseID int32, update domain.MaintenanceExpenseUpdate) (MaintenanceJob, error) {
	if update.Amount == nil && update.Method == nil && update.Notes == nil {
		return MaintenanceJob{}, fmt.Errorf("%w: send amount, method or notes", ErrInvalidMaintenance)
	}
	if update.Amount != nil && *update.Amount <= 0 {
		return MaintenanceJob{}, fmt.Errorf("%w: expense amount must be greater than 0", ErrInvalidMaintenance)
	}
	if update.Method != nil && utf8.RuneCountInString(*update.Method) > 50 {
		return MaintenanceJob{}, fmt.Errorf("%w: expense method must be at most 50 characters", ErrInvalidMaintenance)
	}

	var amount decimal.NullDecimal
	if update.Amount != nil {
		amount = decimal.NullDecimal{Decimal: decimal.NewFromFloat(*update.Amount), Valid: true}
	}
	return s.changeMaintenanceExpense(ctx, jobID, func(q *dm_svc_db.Queries) (int64, error) {
		return q.UpdateMaintenanceExpense(ctx, dm_svc_db.UpdateMaintenanceExpenseParams{
			Amount:        amount,
			PaymentMethod: update.Method,
			Notes:         update.Notes,
			ID:            expenseID,
			MaintenanceID: jobID,
		})
	})
}

// DeleteMaintenanceExpenseService removes an expense from an open or completed job.
func (s *DriverService) DeleteMaintenanceExpenseService(ctx context.Context, jobID, expenseID int32) (MaintenanceJob, error) {
	return s.changeMaintenanceExpense(ctx, jobID, func(q *dm_svc_db.Queries) (int64, error) {
		return q.DeleteMaintenanceExpense(ctx, dm_svc_db.DeleteMaintenanceExpenseParams{
			ID:            expenseID,
			MaintenanceID: jobID,
		})
	})
}

// changeMaintenanceExpense runs change in a transaction and returns the updated
// job. change returns the number of expenses it changed; 0 means not found.
func (s *DriverService) changeMaintenanceExpense(ctx context.Context, jobID int32, change func(*dm_svc_db.Queries) (int64, error)) (MaintenanceJob, error) {
	tx, err := s.cfg.DB.Begin(ctx)
	if err != nil {
		return MaintenanceJob{}, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback(ctx)
	qtx := s.queries.WithTx(tx)

	changed, err := change(qtx)
	if err != nil {
		return MaintenanceJob{}, fmt.Errorf("failed to change maintenance expense: %w", err)
	}
	if changed == 0 {
		return MaintenanceJob{}, ErrMaintenanceExpenseNotFound
	}

	job, err := getMaintenanceJob(ctx, qtx, jobID)
	if err != nil {
		return MaintenanceJob{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return MaintenanceJob{}, fmt.Errorf("failed to commit transaction: %w", err)
	}
	return job, nil
}

// ListMaintenanceService returns the newest jobs first. A nil carID means all cars.
func (s *DriverService) ListMaintenanceService(ctx context.Context, carID *int32) ([]MaintenanceJob, error) {
	rows, err := s.queries.ListMaintenanceJobs(ctx, carID)
	if err != nil {
		return nil, fmt.Errorf("failed to list maintenance jobs: %w", err)
	}

	jobIDs := make([]int32, len(rows))
	for i, row := range rows {
		jobIDs[i] = row.ID
	}
	expenses, err := s.queries.ListMaintenanceExpenses(ctx, jobIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to list maintenance expenses: %w", err)
	}
	expensesByJob := make(map[int32][]dm_svc_db.Transaction)
	for _, expense := range expenses {
		expensesByJob[*expense.MaintenanceID] = append(expensesByJob[*expense.MaintenanceID], expense)
	}

	jobs := make([]MaintenanceJob, len(rows))
	for i, row := range rows {
		jobs[i] = MaintenanceJob{
			GetMaintenanceJobRow: dm_svc_db.GetMaintenanceJobRow(row),
			Expenses:             expensesByJob[row.ID],
		}
	}
	return jobs, nil
}

func addMaintenanceExpense(ctx context.Context, q *dm_svc_db.Queries, jobID int32, expense domain.MaintenanceExpense, userID uuid.UUID) error {
	err := q.CreateMaintenanceExpense(ctx, dm_svc_db.CreateMaintenanceExpenseParams{
		MaintenanceID: jobID,
		Amount:        expense.Amount,
		PaymentMethod: expense.Method,
		HandledBy:     pgtype.UUID{Bytes: userID, Valid: true},
		Notes:         &expense.Notes,
	})
	if err != nil {
		return fmt.Errorf("failed to create maintenance expense: %w", err)
	}
	return nil
}

func getMaintenanceJob(ctx context.Context, q *dm_svc_db.Queries, jobID int32) (MaintenanceJob, error) {
	row, err := q.GetMaintenanceJob(ctx, jobID)
	if err != nil {
		return MaintenanceJob{}, fmt.Errorf("failed to get maintenance job: %w", err)
	}
	expenses, err := q.ListMaintenanceExpenses(ctx, []int32{jobID})
	if err != nil {
		return MaintenanceJob{}, fmt.Errorf("failed to list maintenance expenses: %w", err)
	}
	return MaintenanceJob{GetMaintenanceJobRow: row, Expenses: expenses}, nil
}

func toFloat64(v interface{}) (float64, error) {
	switch value := v.(type) {
	case pgtype.Numeric:
		f, err := value.Float64Value()
		if err != nil {
			return 0, err
		}
		return f.Float64, nil
	case decimal.NullDecimal:
		if value.Valid {
			return value.Decimal.InexactFloat64(), nil
		}
		return 0.0, nil
	default:
		return 0, fmt.Errorf("invalid type assertion: %T", v)
	}
}

func (s *DriverService) GetFinancialSummaryService(ctx context.Context) (domain.FinancialSummary, error) {
	summary, err := s.queries.GetFinancialSummary(ctx)
	if err != nil {
		return domain.FinancialSummary{}, err
	}
	s.logger.Info("Financial summary result", "summary", summary)

	totalRevenue, err := toFloat64(summary.TotalRevenue)
	if err != nil {
		return domain.FinancialSummary{}, err
	}

	maintenanceCost, err := toFloat64(summary.MaintenanceCost)
	if err != nil {
		return domain.FinancialSummary{}, err
	}

	driverPayroll, err := toFloat64(summary.DriverPayroll)
	if err != nil {
		return domain.FinancialSummary{}, err
	}

	totalExpenses := maintenanceCost + driverPayroll + summary.FuelCost + summary.TripExpenses
	netProfit := totalRevenue - totalExpenses
	profitMargin := 0.0
	if totalRevenue > 0 {
		profitMargin = (netProfit / totalRevenue) * 100
	}

	return domain.FinancialSummary{
		Revenue: totalRevenue,
		Expenses: domain.ExpenseSummary{
			Maintenance:   maintenanceCost,
			DriverPayroll: driverPayroll,
			Fuel:          summary.FuelCost,
			TripExpenses:  summary.TripExpenses,
		},
		NetProfit:    netProfit,
		ProfitMargin: profitMargin,
	}, nil
}

func (s *DriverService) GetTripProfitabilityService(ctx context.Context, tripID int32) (domain.TripProfitability, error) {
	profitability, err := s.queries.GetTripProfitability(ctx, tripID)
	if err != nil {
		return domain.TripProfitability{}, err
	}

	totalCost := profitability.FuelCost + profitability.TripExpenses

	return domain.TripProfitability{
		TripID:        tripID,
		TotalRevenue:  profitability.TotalRevenue,
		FuelCost:      profitability.FuelCost,
		TripExpenses:  profitability.TripExpenses,
		TotalCost:     totalCost,
		TotalExpenses: totalCost,
		NetProfit:     profitability.TotalRevenue - totalCost,
	}, nil
}

// RegisterReturnPaymentService records money the driver handed back as a RETURN
// cash entry, and returns the trip with its new totals.
func (s *DriverService) RegisterReturnPaymentService(ctx context.Context, req domain.ReturnPayment, userID uuid.UUID) (dm_svc_db.GetTripDetailRow, error) {
	s.logger.Info("Registering return payment", "tripID", req.TripID)
	if _, err := s.AddTripCashEntry(ctx, CashEntryInput{
		TripID: int32(req.TripID),
		Type:   dm_svc_db.TripCashTypeRETURN,
		Amount: req.Amount,
		Notes:  req.Notes,
		UserID: userID,
	}); err != nil {
		return dm_svc_db.GetTripDetailRow{}, err
	}
	return s.queries.GetTripDetail(ctx, int32(req.TripID))
}

// UpdateTripExpense edits one trip expense entry by its id. Nil fields keep the
// saved value. The entry before and after goes into the audit log.
func (s *DriverService) UpdateTripExpense(ctx context.Context, params dm_svc_db.UpdateTripExpenseParams, userID uuid.UUID) (dm_svc_db.TripExpense, error) {
	s.logger.Info("Updating trip expense", "id", params.ID)
	var expense dm_svc_db.TripExpense
	err := s.inTx(ctx, func(q *dm_svc_db.Queries) error {
		before, err := q.GetTripExpenseForUpdate(ctx, params.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrTripExpenseNotFound
		}
		if err != nil {
			return fmt.Errorf("failed to get trip expense: %w", err)
		}
		if expense, err = q.UpdateTripExpense(ctx, params); err != nil {
			return err
		}
		return addAudit(ctx, q, auditTripExpense, expense.ID, &expense.TripID, "UPDATE", before, expense, userRef(userID))
	})
	return expense, err
}

// CreateFuelLog logs one fill-up. The car is required, but when a trip is given
// and car_id is 0, the trip's car is used. The driver is the trip's driver, or
// otherwise the car's current driver; a driver_id in the request overrides both.
func (s *DriverService) CreateFuelLog(ctx context.Context, params dm_svc_db.CreateFuelLogParams) (dm_svc_db.FuelLog, error) {
	s.logger.Info("Creating fuel log", "car_id", params.CarID, "trip_id", params.TripID)
	if params.Amount <= 0 {
		return dm_svc_db.FuelLog{}, fmt.Errorf("%w: amount must be more than 0", ErrInvalidFuelLog)
	}
	if params.Liters.Valid && !params.Liters.Decimal.IsPositive() {
		return dm_svc_db.FuelLog{}, fmt.Errorf("%w: liters must be more than 0", ErrInvalidFuelLog)
	}
	var tripDriverID *int32
	if params.TripID != nil {
		trip, err := s.queries.GetTripDetail(ctx, *params.TripID)
		if errors.Is(err, pgx.ErrNoRows) {
			return dm_svc_db.FuelLog{}, ErrTripNotFound
		}
		if err != nil {
			return dm_svc_db.FuelLog{}, fmt.Errorf("failed to get trip: %w", err)
		}
		tripDriverID = &trip.DriverID
		if params.CarID == 0 && trip.CarID != nil {
			params.CarID = *trip.CarID
		}
	}
	if params.CarID == 0 {
		return dm_svc_db.FuelLog{}, fmt.Errorf("%w: car_id is required (no trip, or the trip has no car)", ErrInvalidFuelLog)
	}
	car, err := s.queries.GetCarByID(ctx, params.CarID)
	if errors.Is(err, pgx.ErrNoRows) {
		return dm_svc_db.FuelLog{}, ErrCarNotFound
	}
	if err != nil {
		return dm_svc_db.FuelLog{}, fmt.Errorf("failed to get car: %w", err)
	}
	driverID := car.CurrentDriverID
	if tripDriverID != nil {
		driverID = tripDriverID
	}
	if params.DriverID == nil {
		params.DriverID = driverID
	} else if _, err := s.queries.GetDriverByID(ctx, *params.DriverID); errors.Is(err, pgx.ErrNoRows) {
		return dm_svc_db.FuelLog{}, ErrDriverNotFound
	} else if err != nil {
		return dm_svc_db.FuelLog{}, fmt.Errorf("failed to get driver: %w", err)
	}
	if !params.FuelDate.Valid {
		params.FuelDate = pgtype.Date{Time: time.Now(), Valid: true}
	}
	var fuel dm_svc_db.FuelLog
	err = s.inTx(ctx, func(q *dm_svc_db.Queries) error {
		var err error
		if fuel, err = q.CreateFuelLog(ctx, params); err != nil {
			return err
		}
		return addAudit(ctx, q, auditFuelLog, fuel.ID, fuel.TripID, "CREATE", nil, fuel, params.CreatedBy)
	})
	return fuel, err
}

func (s *DriverService) ListFuelLogs(ctx context.Context, params dm_svc_db.ListFuelLogsParams) ([]dm_svc_db.FuelLog, error) {
	logs, err := s.queries.ListFuelLogs(ctx, params)
	if logs == nil && err == nil {
		logs = []dm_svc_db.FuelLog{} // JSON [] instead of null
	}
	return logs, err
}

// UpdateFuelLog corrects a fill-up. Nil fields keep the saved value. The log
// before and after goes into the audit log.
func (s *DriverService) UpdateFuelLog(ctx context.Context, params dm_svc_db.UpdateFuelLogParams, userID uuid.UUID) (dm_svc_db.FuelLog, error) {
	s.logger.Info("Updating fuel log", "id", params.ID)
	if params.Amount.Valid && !params.Amount.Decimal.IsPositive() {
		return dm_svc_db.FuelLog{}, fmt.Errorf("%w: amount must be more than 0", ErrInvalidFuelLog)
	}
	if params.Liters.Valid && !params.Liters.Decimal.IsPositive() {
		return dm_svc_db.FuelLog{}, fmt.Errorf("%w: liters must be more than 0", ErrInvalidFuelLog)
	}
	var fuel dm_svc_db.FuelLog
	err := s.inTx(ctx, func(q *dm_svc_db.Queries) error {
		before, err := q.GetFuelLogForUpdate(ctx, params.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrFuelLogNotFound
		}
		if err != nil {
			return fmt.Errorf("failed to get fuel log: %w", err)
		}
		if fuel, err = q.UpdateFuelLog(ctx, params); err != nil {
			return err
		}
		return addAudit(ctx, q, auditFuelLog, fuel.ID, fuel.TripID, "UPDATE", before, fuel, userRef(userID))
	})
	return fuel, err
}

// DeleteFuelLog deletes a fill-up. The deleted log is kept in the audit log.
func (s *DriverService) DeleteFuelLog(ctx context.Context, id int32, userID uuid.UUID) error {
	s.logger.Info("Deleting fuel log", "id", id)
	return s.inTx(ctx, func(q *dm_svc_db.Queries) error {
		before, err := q.GetFuelLogForUpdate(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrFuelLogNotFound
		}
		if err != nil {
			return fmt.Errorf("failed to get fuel log: %w", err)
		}
		if _, err := q.DeleteFuelLog(ctx, id); err != nil {
			return fmt.Errorf("failed to delete fuel log: %w", err)
		}
		return addAudit(ctx, q, auditFuelLog, before.ID, before.TripID, "DELETE", before, nil, userRef(userID))
	})
}

// ListCosts returns the fuel, trip and driver cost history, newest first.
func (s *DriverService) ListCosts(ctx context.Context, params dm_svc_db.ListCostsParams) ([]dm_svc_db.ListCostsRow, error) {
	if params.CostType != nil {
		switch *params.CostType {
		case "fuel", "trip", "driver":
		default:
			return nil, ErrInvalidCostFilter
		}
	}
	costs, err := s.queries.ListCosts(ctx, params)
	if costs == nil && err == nil {
		costs = []dm_svc_db.ListCostsRow{} // JSON [] instead of null
	}
	return costs, err
}
