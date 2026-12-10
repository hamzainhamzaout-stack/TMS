package driver

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Robotech-Org/driver-management/internal/auth"
	"github.com/Robotech-Org/driver-management/internal/data/dm_svc_db"
	"github.com/Robotech-Org/driver-management/internal/domain"
	"github.com/Robotech-Org/driver-management/utils/responses"
	"github.com/cloudinary/cloudinary-go/v2"
	"github.com/cloudinary/cloudinary-go/v2/api/uploader"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/greatcloak/decimal"
	"github.com/jackc/pgx/v5/pgtype"
)

type DriverHandler struct {
	logger     *slog.Logger
	service    DriverService
	cloudinary *cloudinary.Cloudinary
}

func NewDriverHandler(logger *slog.Logger, service DriverService, cloudinary *cloudinary.Cloudinary) *DriverHandler {
	return &DriverHandler{
		logger:     logger,
		service:    service,
		cloudinary: cloudinary,
	}
}

func (h *DriverHandler) CreateDriver(w http.ResponseWriter, r *http.Request) {
	h.logger.Info("Creating driver")
	var driverData domain.Driver
	if err := json.NewDecoder(r.Body).Decode(&driverData); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	driver, err := h.service.CreateDriver(r.Context(), &driverData)
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
		return
	}
	data := map[string]any{
		"driver": driver.FirstName,
		"id":     driver.ID,
	}
	responses.SuccessJSONResponse("created successfully", data, http.StatusCreated, w)
}

func (h *DriverHandler) ListDrivers(w http.ResponseWriter, r *http.Request) {
	h.logger.Info("Listing drivers")
	drivers, err := h.service.ListDrivers(r.Context())
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
		return
	}
	data := map[string]interface{}{
		"drivers": drivers,
	}
	responses.SuccessJSONResponse("list successfully", data, http.StatusOK, w)
}

func (h *DriverHandler) UpdateDriver(w http.ResponseWriter, r *http.Request) {
	var req domain.Driver
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	// Status used to be accepted here and silently ignored.
	if req.Status != "" {
		responses.ErrorJSONResponse(errors.New("status cannot be changed here: use DELETE /admin/driver/{id} to deactivate or POST /admin/driver/{id}/restore to restore"), http.StatusBadRequest, w, nil)
		return
	}

	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}

	updated, err := h.service.UpdateDriverStatus(r.Context(), int32(id), &req)
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
		return
	}

	data := map[string]string{"driver": updated.FirstName}
	responses.SuccessJSONResponse("updated successfully", data, http.StatusOK, w)
}

func (h *DriverHandler) UploadDriverPicture(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}

	_, err = h.service.GetDriverDetail(r.Context(), int32(id))
	if errors.Is(err, ErrDriverNotFound) {
		responses.ErrorJSONResponse(err, http.StatusNotFound, w, nil)
		return
	}
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
		return
	}

	// Hard cap on the request body, then parse the multipart form.
	r.Body = http.MaxBytesReader(w, r.Body, 10<<20)
	if err := r.ParseMultipartForm(10 << 20); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}

	file, header, err := r.FormFile("picture")
	if err != nil {
		responses.ErrorJSONResponse(errors.New("picture file is required"), http.StatusBadRequest, w, nil)
		return
	}
	defer file.Close()

	h.logger.Info("Uploading driver picture", "driver_id", id, "filename", header.Filename, "size", header.Size)

	pictureURL, err := h.uploadFile(r.Context(), file, uploader.UploadParams{Folder: "drivers"})
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
		return
	}

	// Only ProfilePictureUrl is set, so the service keeps every other field as it is.
	updated, err := h.service.UpdateDriverStatus(r.Context(), int32(id), &domain.Driver{ProfilePictureUrl: &pictureURL})
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
		return
	}

	data := map[string]any{"id": updated.ID, "profile_picture_url": pictureURL}
	responses.SuccessJSONResponse("profile picture updated", data, http.StatusOK, w)
}

func (h *DriverHandler) GetDriverDetail(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}

	driver, err := h.service.GetDriverDetail(r.Context(), int32(id))
	if errors.Is(err, ErrDriverNotFound) {
		responses.ErrorJSONResponse(err, http.StatusNotFound, w, nil)
		return
	}

	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
		return
	}

	responses.SuccessJSONResponse("driver detail", driver, http.StatusOK, w)
}

func (h *DriverHandler) DeleteDriver(w http.ResponseWriter, r *http.Request) {
	driverID, err := parseIDParam(r, "id")
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	permanent, err := isPermanentDelete(r)
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	if permanent {
		err = h.service.PermanentlyDeleteDriver(r.Context(), driverID)
	} else {
		err = h.service.DeleteDriver(r.Context(), driverID)
	}
	if err != nil {
		responses.ErrorJSONResponse(err, errorStatus(err), w, nil)
		return
	}
	if permanent {
		userID, _ := auth.GetUserIDFromContext(r.Context())
		h.logger.Info("Driver permanently deleted", "driverID", driverID, "userID", userID)
	}
	responses.SuccessJSONResponse("deleted successfully", nil, http.StatusOK, w)
}

func (h *DriverHandler) GetDriverLedger(w http.ResponseWriter, r *http.Request) {
	h.logger.Info("Getting driver ledger")
	driverID, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	ledger, err := h.service.GetDriverLedger(r.Context(), int32(driverID))
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
		return
	}
	data := map[string]interface{}{
		"ledger": ledger,
	}
	responses.SuccessJSONResponse("ledger retrieved successfully", data, http.StatusOK, w)
}

func (h *DriverHandler) AddPayroll(w http.ResponseWriter, r *http.Request) {
	driverID, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	var req domain.DriverLedger
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	err = h.service.AddPayrollService(r.Context(), int32(driverID), &req)
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
		return
	}
	responses.SuccessJSONResponse("added successfully", nil, http.StatusOK, w)
}

func (h *DriverHandler) ListCars(w http.ResponseWriter, r *http.Request) {
	h.logger.Info("Listing cars")
	cars, err := h.service.ListCars(r.Context())
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
		return
	}
	data := map[string]interface{}{
		"cars": cars,
	}
	responses.SuccessJSONResponse("list successfully", data, http.StatusOK, w)
}

func (h *DriverHandler) CreateCar(w http.ResponseWriter, r *http.Request) {
	h.logger.Info("Creating cars")
	var carDetail dm_svc_db.Car
	if err := json.NewDecoder(r.Body).Decode(&carDetail); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	car, err := h.service.CreateCar(r.Context(), &carDetail)
	if err != nil {
		responses.ErrorJSONResponse(err, errorStatus(err), w, nil)
		return
	}
	data := map[string]interface{}{
		"car": car,
	}
	responses.SuccessJSONResponse("created successfully", data, http.StatusCreated, w)
}

func (h *DriverHandler) UpdateCar(w http.ResponseWriter, r *http.Request) {
	h.logger.Info("Updating cars")
	var carDetail dm_svc_db.Car
	if err := json.NewDecoder(r.Body).Decode(&carDetail); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	carID, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	carDetail.ID = int32(carID)
	car, err := h.service.UpdateCar(r.Context(), &carDetail)
	if err != nil {
		responses.ErrorJSONResponse(err, errorStatus(err), w, nil)
		return
	}
	data := map[string]interface{}{
		"car": car,
	}
	responses.SuccessJSONResponse("updated successfully", data, http.StatusOK, w)
}

func (h *DriverHandler) UpdateCarStatus(w http.ResponseWriter, r *http.Request) {
	h.logger.Info("Updating cars status")
	carID, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	var carStatus domain.CarStatus
	if err := json.NewDecoder(r.Body).Decode(&carStatus); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	car, err := h.service.UpdateCarStatus(r.Context(), int32(carID), carStatus)
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
		return
	}
	data := map[string]interface{}{
		"car": car,
	}
	responses.SuccessJSONResponse("updated successfully", data, http.StatusOK, w)
}

func (h *DriverHandler) DeleteCar(w http.ResponseWriter, r *http.Request) {
	carID, err := parseIDParam(r, "id")
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	permanent, err := isPermanentDelete(r)
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	if permanent {
		err = h.service.PermanentlyDeleteCar(r.Context(), carID)
	} else {
		err = h.service.DeleteCar(r.Context(), carID)
	}
	if err != nil {
		responses.ErrorJSONResponse(err, errorStatus(err), w, nil)
		return
	}
	if permanent {
		userID, _ := auth.GetUserIDFromContext(r.Context())
		h.logger.Info("Car permanently deleted", "carID", carID, "userID", userID)
	}
	responses.SuccessJSONResponse("deleted successfully", nil, http.StatusOK, w)
}

func (h *DriverHandler) ChangeCarDriver(w http.ResponseWriter, r *http.Request) {
	h.logger.Info("Changing car driver")
	var changeDriver dm_svc_db.ChangeCarDriverParams
	if err := json.NewDecoder(r.Body).Decode(&changeDriver); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	carID, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	if changeDriver.CurrentDriverID == nil {
		responses.ErrorJSONResponse(errors.New("current_driver_id is required"), http.StatusBadRequest, w, nil)
		return
	}
	if err := h.service.ChangeCarDriver(r.Context(), *changeDriver.CurrentDriverID, int32(carID)); err != nil {
		responses.ErrorJSONResponse(err, errorStatus(err), w, nil)
		return
	}
	responses.SuccessJSONResponse("updated successfully", nil, http.StatusOK, w)
}

func (h *DriverHandler) ListTrips(w http.ResponseWriter, r *http.Request) {
	trips, err := h.service.ListTrips(r.Context())
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
		return
	}
	responses.SuccessJSONResponse("list successfully", trips, http.StatusOK, w)
}

func NewNullDecimalFromFloat(f float64) decimal.NullDecimal {
	return decimal.NullDecimal{
		Decimal: decimal.NewFromFloat(f),
		Valid:   true,
	}
}

func (h *DriverHandler) CreateTrip(w http.ResponseWriter, r *http.Request) {
	userID, ok := auth.GetUserIDFromContext(r.Context())
	if !ok {
		responses.ErrorJSONResponse(errors.New("authentication required"), http.StatusUnauthorized, w, nil)
		return
	}
	var req struct {
		DriverID          int32         `json:"driver_id"`
		DriverAllowance   float64       `json:"driver_allowance"`
		Origin            string        `json:"origin"`
		Destination       string        `json:"destination"`
		DepartureTime     domain.MyTime `json:"departure_time"`
		ArrivalTime       domain.MyTime `json:"arrival_time"`
		Items             string        `json:"items"`
		TotalQuote        float64       `json:"total_quote"`
		ItemWeight        float64       `json:"item_weight"`
		CoDriverName      string        `json:"co_driver_name"`
		ClientName        string        `json:"client_name"`
		ClientPhoneNumber string        `json:"client_phone_number"`
		SettlementDueDate domain.MyTime `json:"settlement_due_date"`
		Reference         string        `json:"reference"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	if req.DriverAllowance < 0 {
		responses.ErrorJSONResponse(errors.New("driver_allowance can't be negative"), http.StatusBadRequest, w, nil)
		return
	}
	approvedBy, err := uuid.Parse(userID)
	if err != nil {
		responses.ErrorJSONResponse(errors.New("invalid user ID in token"), http.StatusInternalServerError, w, nil)
		return
	}

	tripData := dm_svc_db.CreateTripParams{
		DriverID:    req.DriverID,
		ApprovedBy:  approvedBy,
		Origin:      &req.Origin,
		Destination: &req.Destination,
		DepartureTime: pgtype.Timestamp{
			Time:  time.Time(req.DepartureTime),
			Valid: true,
		},
		ArrivalTime: pgtype.Timestamp{
			Time:  time.Time(req.ArrivalTime),
			Valid: true,
		},
		Items:             &req.Items,
		TotalQuote:        NewNullDecimalFromFloat(req.TotalQuote),
		ItemWeight:        NewNullDecimalFromFloat(req.ItemWeight),
		CoDriverName:      &req.CoDriverName,
		ClientName:        &req.ClientName,
		ClientPhoneNumber: &req.ClientPhoneNumber,
		SettlementDueDate: pgtype.Date{
			Time:  time.Time(req.SettlementDueDate),
			Valid: true,
		},
		Status: dm_svc_db.NullTripStatus{
			TripStatus: dm_svc_db.TripStatusPLANNED,
			Valid:      true,
		},
		Reference: &req.Reference,
	}
	// The allowance is recorded as the first cash entry, made by this user.
	tripID, err := h.service.CreateTrip(r.Context(), tripData, req.DriverAllowance, approvedBy)
	if err != nil {
		responses.ErrorJSONResponse(err, errorStatus(err), w, nil)
		return
	}
	responses.SuccessJSONResponse("created successfully", map[string]interface{}{"id": tripID}, http.StatusCreated, w)
}

func (h *DriverHandler) UpdateTrip(w http.ResponseWriter, r *http.Request) {
	userID, ok := auth.GetUserIDFromContext(r.Context())
	if !ok {
		responses.ErrorJSONResponse(errors.New("authentication required"), http.StatusUnauthorized, w, nil)
		return
	}
	tripID := chi.URLParam(r, "id")

	if tripID == "" {
		responses.ErrorJSONResponse(errors.New("trip id is required"), http.StatusBadRequest, w, nil)
		return
	}

	tripIDInt, err := strconv.Atoi(tripID)
	if err != nil {
		responses.ErrorJSONResponse(errors.New("invalid trip id"), http.StatusBadRequest, w, nil)
		return
	}

	// Pointers, so a field missing from the JSON stays nil and the saved value is kept.
	var req struct {
		DriverID          *int32         `json:"driver_id"`
		DriverAllowance   *float64       `json:"driver_allowance"`
		Origin            *string        `json:"origin"`
		Destination       *string        `json:"destination"`
		DepartureTime     *domain.MyTime `json:"departure_time"`
		ArrivalTime       *domain.MyTime `json:"arrival_time"`
		Items             *string        `json:"items"`
		TotalQuote        *float64       `json:"total_quote"`
		PaidAmount        *float64       `json:"paid_amount"`
		ItemWeight        *float64       `json:"item_weight"`
		CoDriverName      *string        `json:"co_driver_name"`
		ClientName        *string        `json:"client_name"`
		ClientPhoneNumber *string        `json:"client_phone_number"`
		SettlementDueDate *domain.MyTime `json:"settlement_due_date"`
		Reference         *string        `json:"reference"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}

	if req.DriverAllowance != nil && *req.DriverAllowance < 0 {
		responses.ErrorJSONResponse(errors.New("driver_allowance can't be negative"), http.StatusBadRequest, w, nil)
		return
	}
	if req.PaidAmount != nil && *req.PaidAmount < 0 {
		responses.ErrorJSONResponse(errors.New("paid_amount can't be negative"), http.StatusBadRequest, w, nil)
		return
	}

	approvedBy, err := uuid.Parse(userID)
	if err != nil {
		responses.ErrorJSONResponse(errors.New("invalid user ID in token"), http.StatusInternalServerError, w, nil)
		return
	}

	tripData := dm_svc_db.UpdateTripParams{
		ID:                int32(tripIDInt),
		ApprovedBy:        approvedBy,
		Origin:            req.Origin,
		Destination:       req.Destination,
		Items:             req.Items,
		CoDriverName:      req.CoDriverName,
		ClientName:        req.ClientName,
		ClientPhoneNumber: req.ClientPhoneNumber,
		Reference:         req.Reference,
	}

	// driver_id is NOT NULL, so sqlc made it a plain value that can't be nil.
	// If it is missing, keep the trip's current driver.
	if req.DriverID == nil {
		current, err := h.service.GetTripDetailService(r.Context(), int32(tripIDInt))
		if err != nil {
			responses.ErrorJSONResponse(errors.New("trip not found"), http.StatusNotFound, w, nil)
			return
		}
		tripData.DriverID = current.DriverID
	} else {
		tripData.DriverID = *req.DriverID
	}
	if req.DepartureTime != nil {
		tripData.DepartureTime = pgtype.Timestamp{Time: time.Time(*req.DepartureTime), Valid: true}
	}
	if req.ArrivalTime != nil {
		tripData.ArrivalTime = pgtype.Timestamp{Time: time.Time(*req.ArrivalTime), Valid: true}
	}
	if req.SettlementDueDate != nil {
		tripData.SettlementDueDate = pgtype.Date{Time: time.Time(*req.SettlementDueDate), Valid: true}
	}
	if req.TotalQuote != nil {
		tripData.TotalQuote = NewNullDecimalFromFloat(*req.TotalQuote)
	}
	// paid_amount here is the new total; the service records the difference as
	// an INCOME_ADJUSTMENT entry, so the change stays on record.
	if req.PaidAmount != nil {
		tripData.PaidAmount = NewNullDecimalFromFloat(*req.PaidAmount)
	}
	if req.ItemWeight != nil {
		tripData.ItemWeight = NewNullDecimalFromFloat(*req.ItemWeight)
	}
	// driver_allowance here is the new total; the service records the
	// difference as a cash entry, so the change stays on record.
	trip, err := h.service.UpdateTrip(r.Context(), &tripData, req.DriverAllowance, approvedBy)
	if err != nil {
		responses.ErrorJSONResponse(err, errorStatus(err), w, nil)
		return
	}

	responses.SuccessJSONResponse("updated successfully", trip, http.StatusOK, w)
}

func (h *DriverHandler) ChangeTripStatus(w http.ResponseWriter, r *http.Request) {
	id, err := parseIDParam(r, "id")
	if err != nil {
		responses.ErrorJSONResponse(errors.New("invalid trip id"), http.StatusBadRequest, w, nil)
		return
	}
	var req struct {
		Status dm_svc_db.TripStatus `json:"status"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	trip, err := h.service.ChangeTripStatus(r.Context(), id, req.Status)
	if err != nil {
		responses.ErrorJSONResponse(err, errorStatus(err), w, nil)
		return
	}
	responses.SuccessJSONResponse("trip status updated successfully", trip, http.StatusOK, w)
}

func (h *DriverHandler) DeleteTrip(w http.ResponseWriter, r *http.Request) {
	tripID, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	if err := h.service.DeleteTrip(r.Context(), int32(tripID)); err != nil {
		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
		return
	}
	responses.SuccessJSONResponse("deleted successfully", nil, http.StatusOK, w)
}

func (h *DriverHandler) ChangeTripDriver(w http.ResponseWriter, r *http.Request) {
	var tripData dm_svc_db.UpdateTripDriverParams
	if err := json.NewDecoder(r.Body).Decode(&tripData); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	trip, err := h.service.ChangeTripDriver(r.Context(), &tripData)
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
		return
	}

	responses.SuccessJSONResponse("changed successfully", trip, http.StatusOK, w)
}

func (h *DriverHandler) TripDetail(w http.ResponseWriter, r *http.Request) {

	tripID, err := strconv.Atoi(chi.URLParam(r, "id"))

	if err != nil {

		h.logger.Error("Failed to parse trip ID", "error", err)

		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)

		return

	}

	trip, err := h.service.GetTripDetailService(r.Context(), int32(tripID))

	if err != nil {

		h.logger.Error("Failed to get trip detail", "error", err)

		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)

		return

	}

	responses.SuccessJSONResponse("Trip detail retrieved successfully", trip, http.StatusOK, w)

}

// ListTripExpenses: GET /finance/trip/{id}/expenses?expense_id=. Returns the
// trip's expense entries and their total, for one expense type if given.
func (h *DriverHandler) ListTripExpenses(w http.ResponseWriter, r *http.Request) {
	tripID, err := parseIDParam(r, "id")
	if err != nil {
		responses.ErrorJSONResponse(errors.New("invalid trip id"), http.StatusBadRequest, w, nil)
		return
	}
	expenseID, err := optionalInt(r, "expense_id")
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	filter := int32(0)
	if expenseID != nil {
		filter = *expenseID
	}
	expenses, err := h.service.ListTripExpenses(r.Context(), tripID, filter)
	if err != nil {
		responses.ErrorJSONResponse(err, errorStatus(err), w, nil)
		return
	}
	total := 0.0
	for _, e := range expenses {
		total += e.Cost
	}
	if expenses == nil {
		expenses = []dm_svc_db.ListTripExpensesRow{}
	}
	responses.SuccessJSONResponse("trip expenses retrieved successfully", map[string]any{
		"expense_id": expenseID,
		"count":      len(expenses),
		"total":      total,
		"expenses":   expenses,
	}, http.StatusOK, w)
}

// func (h *DriverHandler) CreateTripExpenses(w http.ResponseWriter, r *http.Request) {
// 	h.logger.Info("creating trips and expenses")

// 	tripID, err := strconv.Atoi(chi.URLParam(r, "trip-id"))
// 	if err != nil {
// 		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
// 		return
// 	}

//		var createTripExpense TripExpense
//	}
func (h *DriverHandler) CreateTripExpenseHandler(w http.ResponseWriter, r *http.Request) {
	userID, err := currentUser(r)
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusUnauthorized, w, nil)
		return
	}
	tripID, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}

	if err := r.ParseMultipartForm(10 << 20); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}

	var receiptURL string

	file, header, err := r.FormFile("receipt")
	if err != nil {
		// if !errors.Is(err, http.ErrMissingFile) {
		// 	responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		// 	return
		// }
		log.Printf("No receipt uploaded")
		// No receipt uploaded → proceed without uploading
	} else {
		defer file.Close()

		h.logger.Info("Uploading receipt", "filename", header.Filename, "size", header.Size)

		receiptURL, err = h.uploadFile(r.Context(), file, uploader.UploadParams{})
		if err != nil {
			responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
			return
		}
	}

	expenseIDStr := r.FormValue("expense_id")
	if expenseIDStr == "" {
		responses.ErrorJSONResponse(errors.New("expense_id is required"), http.StatusBadRequest, w, nil)
		return
	}

	costStr := r.FormValue("cost")
	if costStr == "" {
		responses.ErrorJSONResponse(errors.New("cost is required"), http.StatusBadRequest, w, nil)
		return
	}

	cost, err := strconv.ParseFloat(costStr, 64)
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}

	expenseID, err := strconv.Atoi(expenseIDStr)
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}

	dateStr := r.FormValue("transaction_date")
	if dateStr == "" {
		responses.ErrorJSONResponse(errors.New("transaction_date is required"), http.StatusBadRequest, w, nil)
		return
	}

	parsedTime, err := time.Parse("2006-01-02T15:04", dateStr)
	if err != nil {
		responses.ErrorJSONResponse(fmt.Errorf("invalid date format: %v", err), http.StatusBadRequest, w, nil)
		return
	}

	transactionDate := domain.MyTime(parsedTime)

	remark := r.FormValue("remark")
	if remark == "" {
		log.Printf("remark is empty but continue")
	}

	expenseTrip := domain.TripExpense{
		TripID:          tripID,
		ExpenseID:       expenseID,
		Cost:            cost,
		ImageURL:        receiptURL,
		Remark:          remark,
		TransactionDate: transactionDate,
	}

	res, err := h.service.CreateTripExpenseService(r.Context(), expenseTrip, userID)
	if err != nil {
		responses.ErrorJSONResponse(err, errorStatus(err), w, nil)
		return
	}

	// Returns the whole entry, including its id, which is needed to edit it.
	responses.SuccessJSONResponse("expense added successfully", res, http.StatusOK, w)
}

// func (h *DriverHandler) CreateTripExpenseHandler(w http.ResponseWriter, r *http.Request) {

// 	h.logger.Info("Uploading receipt")

// 	tripID, err := strconv.Atoi(chi.URLParam(r, "id"))

// 	if err != nil {
// 		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
// 		return
// 	}

// 	if err := r.ParseMultipartForm(10 << 20); err != nil {
// 		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
// 		return
// 	}
// 	file, header, err := r.FormFile("receipt")
// 	if err != nil {
// 		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
// 		return
// 	}
// 	defer file.Close()

// 	h.logger.Info("File uploaded successfully", "filename", header.Filename, "size", header.Size)

// 	uploadResult, err := h.cloudinary.Upload.Upload(r.Context(), file, uploader.UploadParams{})
// 	if err != nil {
// 		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
// 		return
// 	}
// 	receiptURL := uploadResult.SecureURL
// 	// if err := h.service.UploadReceiptService(r.Context(), int32(tripID), receiptURL); err != nil {
// 	// 	responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
// 	// 	return
// 	// }

// 	expenseIDStr := r.FormValue("expense_id")
// 	if expenseIDStr == "" {
// 		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
// 		return
// 	}
// 	costStr := r.FormValue("cost")
// 	if costStr == "" {
// 		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
// 		return
// 	}
// 	cost, err := strconv.ParseFloat(costStr, 64)
// 	if err != nil {
// 		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
// 		return
// 	}

// 	expenseID, err := strconv.Atoi(expenseIDStr)
// 	if err != nil {
// 		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
// 		return
// 	}

// 	expenseTrip := domain.TripExpense{
// 		TripID:    tripID,
// 		ExpenseID: expenseID,
// 		Cost:      cost,
// 		ImageURL:  receiptURL,
// 	}
// 	res, err := h.service.CreateTripExpenseService(r.Context(), expenseTrip)
// 	responses.SuccessJSONResponse("receipt uploaded successfully", res.TripID, http.StatusOK, w)
// }

func (h *DriverHandler) GetExpenseTypes(w http.ResponseWriter, r *http.Request) {

	h.logger.Info("Getting expense types")

	expenseTypes, err := h.service.GetExpenseTypesService(r.Context())
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
		return
	}
	responses.SuccessJSONResponse("expense types retrieved successfully", expenseTypes, http.StatusOK, w)
}

type ExpenseType struct {
	Name string `json:"name"`
}

func (h *DriverHandler) CreateExpense(w http.ResponseWriter, r *http.Request) {
	h.logger.Info("Creating expense")
	var expenseData ExpenseType
	if err := json.NewDecoder(r.Body).Decode(&expenseData); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}

	expense, err := h.service.CreateExpenseService(r.Context(), expenseData.Name)
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
		return
	}

	data := map[string]interface{}{
		"id": expense.ID,
	}

	responses.SuccessJSONResponse("expense created successfully", data, http.StatusCreated, w)
}

func (h *DriverHandler) UpdateExpense(w http.ResponseWriter, r *http.Request) {
	h.logger.Info("Updating expense")
	var expenseData ExpenseType
	if err := json.NewDecoder(r.Body).Decode(&expenseData); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}

	expenseID, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}

	expense, err := h.service.UpdateExpenseService(r.Context(), int32(expenseID), expenseData.Name)
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
		return
	}

	data := map[string]interface{}{
		"id": expense.ID,
	}

	responses.SuccessJSONResponse("expense updated successfully", data, http.StatusOK, w)
}

func (h *DriverHandler) DeleteExpense(w http.ResponseWriter, r *http.Request) {
	h.logger.Info("Deleting expense")
	expenseID, err := strconv.Atoi(chi.URLParam(r, "id"))
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}

	if err := h.service.DeleteExpenseService(r.Context(), int32(expenseID)); err != nil {
		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
		return
	}

	responses.SuccessJSONResponse("expense deleted successfully", nil, http.StatusOK, w)
}

func (h *DriverHandler) GetStats(w http.ResponseWriter, r *http.Request) {

	h.logger.Info("Getting stats")

	stats, err := h.service.GetStatsService(r.Context())
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
		return
	}
	responses.SuccessJSONResponse("stats retrieved successfully", stats, http.StatusOK, w)
}

func (h *DriverHandler) RegisterAdvancePayment(w http.ResponseWriter, r *http.Request) {
	h.logger.Info("Registering advance payments")

	userID, ok := auth.GetUserIDFromContext(r.Context())
	if !ok {
		responses.ErrorJSONResponse(errors.New("authentication required"), http.StatusUnauthorized, w, nil)
		return
	}

	var req domain.Transaction
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	transaction, err := h.service.RegisterAdvancePaymentService(r.Context(), req, userID)
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
		return
	}
	responses.SuccessJSONResponse("transaction created successfully", transaction, http.StatusOK, w)
}

func (h *DriverHandler) RegisterFinalPayment(w http.ResponseWriter, r *http.Request) {
	h.logger.Info("Registering final payments")

	userID, ok := auth.GetUserIDFromContext(r.Context())
	if !ok {
		responses.ErrorJSONResponse(fmt.Errorf("unauthorized action"), http.StatusUnauthorized, w, nil)
		return
	}

	var req domain.Transaction
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	transaction, err := h.service.RegisterFinalPaymentService(r.Context(), req, userID)
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
		return
	}
	responses.SuccessJSONResponse("transaction created successfully", transaction, http.StatusOK, w)
}

func (h *DriverHandler) RegisterMaintenance(w http.ResponseWriter, r *http.Request) {
	h.logger.Info("Registering maintenance")

	userID, ok := auth.GetUserIDFromContext(r.Context())
	if !ok {
		responses.ErrorJSONResponse(errors.New("authentication required"), http.StatusUnauthorized, w, nil)
		return
	}
	handledBy, err := uuid.Parse(userID)
	if err != nil {
		responses.ErrorJSONResponse(errors.New("invalid user ID in token"), http.StatusInternalServerError, w, nil)
		return
	}

	var req domain.MaintenanceAddition
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	maintenance, err := h.service.RegisterMaintenanceService(r.Context(), req, handledBy)
	if err != nil {
		responses.ErrorJSONResponse(err, errorStatus(err), w, nil)
		return
	}
	responses.SuccessJSONResponse("maintenance created successfully", maintenance, http.StatusOK, w)
}

func (h *DriverHandler) UpdateMaintenance(w http.ResponseWriter, r *http.Request) {
	h.logger.Info("Updating maintenance")

	userID, ok := auth.GetUserIDFromContext(r.Context())
	if !ok {
		responses.ErrorJSONResponse(errors.New("authentication required"), http.StatusUnauthorized, w, nil)
		return
	}
	handledBy, err := uuid.Parse(userID)
	if err != nil {
		responses.ErrorJSONResponse(errors.New("invalid user ID in token"), http.StatusInternalServerError, w, nil)
		return
	}

	id, err := parseIDParam(r, "id")
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	var req domain.MaintenanceUpdate
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	maintenance, err := h.service.UpdateMaintenanceService(r.Context(), id, req, handledBy)
	if err != nil {
		responses.ErrorJSONResponse(err, errorStatus(err), w, nil)
		return
	}
	responses.SuccessJSONResponse("maintenance updated successfully", maintenance, http.StatusOK, w)
}

func (h *DriverHandler) UpdateMaintenanceExpense(w http.ResponseWriter, r *http.Request) {
	jobID, err := parseIDParam(r, "id")
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	expenseID, err := parseIDParam(r, "expenseId")
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	var req domain.MaintenanceExpenseUpdate
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	maintenance, err := h.service.UpdateMaintenanceExpenseService(r.Context(), jobID, expenseID, req)
	if err != nil {
		responses.ErrorJSONResponse(err, errorStatus(err), w, nil)
		return
	}
	userID, _ := auth.GetUserIDFromContext(r.Context())
	h.logger.Info("Maintenance expense updated", "jobID", jobID, "expenseID", expenseID, "userID", userID)
	responses.SuccessJSONResponse("maintenance expense updated successfully", maintenance, http.StatusOK, w)
}

func (h *DriverHandler) DeleteMaintenanceExpense(w http.ResponseWriter, r *http.Request) {
	jobID, err := parseIDParam(r, "id")
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	expenseID, err := parseIDParam(r, "expenseId")
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	maintenance, err := h.service.DeleteMaintenanceExpenseService(r.Context(), jobID, expenseID)
	if err != nil {
		responses.ErrorJSONResponse(err, errorStatus(err), w, nil)
		return
	}
	userID, _ := auth.GetUserIDFromContext(r.Context())
	h.logger.Info("Maintenance expense deleted", "jobID", jobID, "expenseID", expenseID, "userID", userID)
	responses.SuccessJSONResponse("maintenance expense deleted successfully", maintenance, http.StatusOK, w)
}

func (h *DriverHandler) ListMaintenance(w http.ResponseWriter, r *http.Request) {
	h.logger.Info("Listing maintenance")

	var carID *int32
	if value := r.URL.Query().Get("car_id"); value != "" {
		parsed, err := strconv.ParseInt(value, 10, 32)
		if err != nil {
			responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
			return
		}
		id := int32(parsed)
		carID = &id
	}

	jobs, err := h.service.ListMaintenanceService(r.Context(), carID)
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
		return
	}
	responses.SuccessJSONResponse("maintenance retrieved successfully", jobs, http.StatusOK, w)
}

// parseIDParam rejects ids that do not fit in an int32. Converting them with
// int32() instead would turn them into a different id.
func parseIDParam(r *http.Request, name string) (int32, error) {
	id, err := strconv.ParseInt(chi.URLParam(r, name), 10, 32)
	return int32(id), err
}

// isPermanentDelete reads ?permanent=. Without it, deletes are soft deletes.
func isPermanentDelete(r *http.Request) (bool, error) {
	value := r.URL.Query().Get("permanent")
	if value == "" {
		return false, nil
	}
	return strconv.ParseBool(value)
}

func errorStatus(err error) int {
	switch {
	case errors.Is(err, ErrInvalidMaintenance),
		errors.Is(err, ErrInvalidTripStatus),
		errors.Is(err, ErrInvalidTripReference),
		errors.Is(err, ErrInvalidFuelLog),
		errors.Is(err, ErrInvalidCostFilter),
		errors.Is(err, ErrInvalidCashEntry):
		return http.StatusBadRequest
	case errors.Is(err, ErrDriverNotFound),
		errors.Is(err, ErrCarNotFound),
		errors.Is(err, ErrTripNotFound),
		errors.Is(err, ErrMaintenanceNotFound),
		errors.Is(err, ErrMaintenanceExpenseNotFound),
		errors.Is(err, ErrTripExpenseNotFound),
		errors.Is(err, ErrFuelLogNotFound):
		return http.StatusNotFound
	case errors.Is(err, ErrDriverNotInactive),
		errors.Is(err, ErrDriverHasHistory),
		errors.Is(err, ErrCarInactive),
		errors.Is(err, ErrCarNotInactive),
		errors.Is(err, ErrCarHasHistory),
		errors.Is(err, ErrMaintenanceOpen),
		errors.Is(err, ErrMaintenanceCompleted),
		errors.Is(err, ErrDriverBusy),
		errors.Is(err, ErrCarBusy),
		errors.Is(err, ErrDriverHasCar),
		errors.Is(err, ErrDriverNotDeleted),
		errors.Is(err, ErrTripReferenceTaken),
		errors.Is(err, ErrTripNotPaid),
		errors.Is(err, ErrCashTotalNegative):
		return http.StatusConflict
	default:
		return http.StatusInternalServerError
	}
}

func (h *DriverHandler) GetFinancialSummary(w http.ResponseWriter, r *http.Request) {
	h.logger.Info("Getting financial summary")

	summary, err := h.service.GetFinancialSummaryService(r.Context())
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
		return
	}
	responses.SuccessJSONResponse("financial summary retrieved successfully", summary, http.StatusOK, w)
}

func (h *DriverHandler) GetTripProfitability(w http.ResponseWriter, r *http.Request) {
	h.logger.Info("Getting trip profitability")

	tripID, err := strconv.Atoi(chi.URLParam(r, "tripId"))
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}

	profitability, err := h.service.GetTripProfitabilityService(r.Context(), int32(tripID))
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
		return
	}
	responses.SuccessJSONResponse("trip profitability retrieved successfully", profitability, http.StatusOK, w)
}

func (h *DriverHandler) RegisterReturnPayment(w http.ResponseWriter, r *http.Request) {
	h.logger.Info("Registering return payment")

	userID, err := currentUser(r)
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusUnauthorized, w, nil)
		return
	}

	var req domain.ReturnPayment
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	payment, err := h.service.RegisterReturnPaymentService(r.Context(), req, userID)
	if err != nil {
		responses.ErrorJSONResponse(err, errorStatus(err), w, nil)
		return
	}
	responses.SuccessJSONResponse("return payment created successfully", payment, http.StatusOK, w)
}

// UpdateTripExpense edits one trip expense entry: PATCH /finance/trip-expense/{id},
// where id is the entry's id. Every field is optional; a missing one keeps its value.
func (h *DriverHandler) UpdateTripExpense(w http.ResponseWriter, r *http.Request) {
	userID, err := currentUser(r)
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusUnauthorized, w, nil)
		return
	}
	id, err := parseIDParam(r, "id")
	if err != nil {
		responses.ErrorJSONResponse(errors.New("invalid trip expense id"), http.StatusBadRequest, w, nil)
		return
	}
	if err := r.ParseMultipartForm(10 << 20); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	params := dm_svc_db.UpdateTripExpenseParams{ID: id}
	if params.ExpensesID, err = optionalInt(r, "expense_id"); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	cost, err := optionalFloat(r, "cost")
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	if cost != nil {
		params.Cost = NewNullDecimalFromFloat(*cost)
	}
	if params.TransactionDate, err = optionalDate(r, "transaction_date"); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	params.Remark = optionalText(r, "remark")
	if params.ReceiptUrl, err = h.receiptFromForm(r); err != nil {
		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
		return
	}

	res, err := h.service.UpdateTripExpense(r.Context(), params, userID)
	if err != nil {
		responses.ErrorJSONResponse(err, errorStatus(err), w, nil)
		return
	}
	responses.SuccessJSONResponse("expense updated successfully", res, http.StatusOK, w)
}

func (h *DriverHandler) UpdateAdvancePayment(w http.ResponseWriter, r *http.Request) {
	h.logger.Info("Updating advance payment")

	userID, ok := auth.GetUserIDFromContext(r.Context())
	if !ok {
		responses.ErrorJSONResponse(errors.New("authentication required"), http.StatusUnauthorized, w, nil)
		return
	}

	transactionIDStr := chi.URLParam(r, "id")
	id64, err := strconv.ParseInt(transactionIDStr, 10, 32)
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	transactionID := int32(id64)

	var req domain.Transaction
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}

	transaction, err := h.service.UpdateAdvancePaymentService(r.Context(), transactionID, req, userID)
	if errors.Is(err, ErrNotAdvancePayment) || errors.Is(err, ErrNotSettlementPayment) {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
		return
	}

	responses.SuccessJSONResponse("advance payment updated successfully", transaction, http.StatusOK, w)
}

func (h *DriverHandler) UpdateSettlementPayment(w http.ResponseWriter, r *http.Request) {
	h.logger.Info("Updating settlement payment")

	userID, ok := auth.GetUserIDFromContext(r.Context())
	if !ok {
		responses.ErrorJSONResponse(errors.New("authentication required"), http.StatusUnauthorized, w, nil)
		return
	}

	transactionIDStr := chi.URLParam(r, "id")
	id64, err := strconv.ParseInt(transactionIDStr, 10, 32)
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	transactionID := int32(id64)

	var req domain.Transaction
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}

	transaction, err := h.service.UpdateSettlementPaymentService(r.Context(), transactionID, req, userID)
	if errors.Is(err, ErrNotAdvancePayment) || errors.Is(err, ErrNotSettlementPayment) {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
		return
	}

	responses.SuccessJSONResponse("settlement payment updated successfully", transaction, http.StatusOK, w)
}

// ===== Form and query helpers =====

// optionalInt reads an integer form or query value; empty means not sent.
func optionalInt(r *http.Request, key string) (*int32, error) {
	value := strings.TrimSpace(r.FormValue(key))
	if value == "" {
		return nil, nil
	}
	parsed, err := strconv.ParseInt(value, 10, 32)
	if err != nil {
		return nil, fmt.Errorf("%s must be a whole number", key)
	}
	n := int32(parsed)
	return &n, nil
}

// optionalFloat reads a number form or query value; empty means not sent.
func optionalFloat(r *http.Request, key string) (*float64, error) {
	value := strings.TrimSpace(r.FormValue(key))
	if value == "" {
		return nil, nil
	}
	parsed, err := strconv.ParseFloat(value, 64)
	if err != nil {
		return nil, fmt.Errorf("%s must be a number", key)
	}
	return &parsed, nil
}

// optionalDate reads a date as 2006-01-02 or 2006-01-02T15:04; empty means not sent.
func optionalDate(r *http.Request, key string) (pgtype.Date, error) {
	value := strings.TrimSpace(r.FormValue(key))
	if value == "" {
		return pgtype.Date{}, nil
	}
	for _, layout := range []string{"2006-01-02", "2006-01-02T15:04", "2006-01-02T15:04:05"} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return pgtype.Date{Time: parsed, Valid: true}, nil
		}
	}
	return pgtype.Date{}, fmt.Errorf("%s must look like 2026-12-31", key)
}

// optionalText reads a text form value; empty means not sent.
func optionalText(r *http.Request, key string) *string {
	value := strings.TrimSpace(r.FormValue(key))
	if value == "" {
		return nil
	}
	return &value
}

// receiptFromForm uploads the "receipt" file if one was sent and returns its URL.
func (h *DriverHandler) receiptFromForm(r *http.Request) (*string, error) {
	file, header, err := r.FormFile("receipt")
	if errors.Is(err, http.ErrMissingFile) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	h.logger.Info("Uploading receipt", "filename", header.Filename, "size", header.Size)
	url, err := h.uploadFile(r.Context(), file, uploader.UploadParams{})
	if err != nil {
		return nil, err
	}
	return &url, nil
}

// ===== Fuel log =====

// CreateFuelLog: POST /finance/fuel (multipart form).
// Fields: car_id (required unless trip_id has a car), amount (required), trip_id, driver_id, liters,
// fuel_date (2026-12-31, default today), notes, receipt (file).
func (h *DriverHandler) CreateFuelLog(w http.ResponseWriter, r *http.Request) {
	userID, ok := auth.GetUserIDFromContext(r.Context())
	if !ok {
		responses.ErrorJSONResponse(errors.New("authentication required"), http.StatusUnauthorized, w, nil)
		return
	}
	userUUID, err := uuid.Parse(userID)
	if err != nil {
		responses.ErrorJSONResponse(errors.New("invalid user ID in token"), http.StatusInternalServerError, w, nil)
		return
	}
	if err := r.ParseMultipartForm(10 << 20); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}

	params := dm_svc_db.CreateFuelLogParams{
		CreatedBy: pgtype.UUID{Bytes: userUUID, Valid: true},
		Notes:     optionalText(r, "notes"),
	}
	carID, err := optionalInt(r, "car_id")
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	if carID != nil {
		params.CarID = *carID // 0 means "use the trip's car"; the service checks it
	}
	amount, err := optionalFloat(r, "amount")
	if err == nil && amount == nil {
		err = errors.New("amount is required")
	}
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	params.Amount = *amount
	if params.TripID, err = optionalInt(r, "trip_id"); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	if params.DriverID, err = optionalInt(r, "driver_id"); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	liters, err := optionalFloat(r, "liters")
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	if liters != nil {
		params.Liters = NewNullDecimalFromFloat(*liters)
	}
	if params.FuelDate, err = optionalDate(r, "fuel_date"); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	if params.ReceiptUrl, err = h.receiptFromForm(r); err != nil {
		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
		return
	}

	fuel, err := h.service.CreateFuelLog(r.Context(), params)
	if err != nil {
		responses.ErrorJSONResponse(err, errorStatus(err), w, nil)
		return
	}
	responses.SuccessJSONResponse("fuel logged successfully", fuel, http.StatusCreated, w)
}

// ListFuelLogs: GET /finance/fuel?car_id=&trip_id=&driver_id=&from=2026-12-01&to=2026-12-31
func (h *DriverHandler) ListFuelLogs(w http.ResponseWriter, r *http.Request) {
	var params dm_svc_db.ListFuelLogsParams
	var err error
	if params.CarID, err = optionalInt(r, "car_id"); err == nil {
		if params.TripID, err = optionalInt(r, "trip_id"); err == nil {
			if params.DriverID, err = optionalInt(r, "driver_id"); err == nil {
				if params.FromDate, err = optionalDate(r, "from"); err == nil {
					params.ToDate, err = optionalDate(r, "to")
				}
			}
		}
	}
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	logs, err := h.service.ListFuelLogs(r.Context(), params)
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
		return
	}
	responses.SuccessJSONResponse("fuel logs retrieved successfully", logs, http.StatusOK, w)
}

// UpdateFuelLog: PATCH /finance/fuel/{id} (multipart form). Fields: amount,
// liters, fuel_date, notes, receipt. A missing field keeps its value.
func (h *DriverHandler) UpdateFuelLog(w http.ResponseWriter, r *http.Request) {
	userID, err := currentUser(r)
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusUnauthorized, w, nil)
		return
	}
	id, err := parseIDParam(r, "id")
	if err != nil {
		responses.ErrorJSONResponse(errors.New("invalid fuel log id"), http.StatusBadRequest, w, nil)
		return
	}
	if err := r.ParseMultipartForm(10 << 20); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	params := dm_svc_db.UpdateFuelLogParams{ID: id, Notes: optionalText(r, "notes")}
	amount, err := optionalFloat(r, "amount")
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	if amount != nil {
		params.Amount = NewNullDecimalFromFloat(*amount)
	}
	liters, err := optionalFloat(r, "liters")
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	if liters != nil {
		params.Liters = NewNullDecimalFromFloat(*liters)
	}
	if params.FuelDate, err = optionalDate(r, "fuel_date"); err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	if params.ReceiptUrl, err = h.receiptFromForm(r); err != nil {
		responses.ErrorJSONResponse(err, http.StatusInternalServerError, w, nil)
		return
	}

	fuel, err := h.service.UpdateFuelLog(r.Context(), params, userID)
	if err != nil {
		responses.ErrorJSONResponse(err, errorStatus(err), w, nil)
		return
	}
	responses.SuccessJSONResponse("fuel log updated successfully", fuel, http.StatusOK, w)
}

// DeleteFuelLog: DELETE /finance/fuel/{id}
func (h *DriverHandler) DeleteFuelLog(w http.ResponseWriter, r *http.Request) {
	userID, err := currentUser(r)
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusUnauthorized, w, nil)
		return
	}
	id, err := parseIDParam(r, "id")
	if err != nil {
		responses.ErrorJSONResponse(errors.New("invalid fuel log id"), http.StatusBadRequest, w, nil)
		return
	}
	if err := h.service.DeleteFuelLog(r.Context(), id, userID); err != nil {
		responses.ErrorJSONResponse(err, errorStatus(err), w, nil)
		return
	}
	responses.SuccessJSONResponse("fuel log deleted successfully", nil, http.StatusOK, w)
}

// ListCosts: GET /finance/costs?type=fuel|trip|driver&trip_id=&driver_id=&car_id=&from=&to=
func (h *DriverHandler) ListCosts(w http.ResponseWriter, r *http.Request) {
	params := dm_svc_db.ListCostsParams{CostType: optionalText(r, "type")}
	var err error
	if params.TripID, err = optionalInt(r, "trip_id"); err == nil {
		if params.DriverID, err = optionalInt(r, "driver_id"); err == nil {
			if params.CarID, err = optionalInt(r, "car_id"); err == nil {
				if params.FromDate, err = optionalDate(r, "from"); err == nil {
					params.ToDate, err = optionalDate(r, "to")
				}
			}
		}
	}
	if err != nil {
		responses.ErrorJSONResponse(err, http.StatusBadRequest, w, nil)
		return
	}
	costs, err := h.service.ListCosts(r.Context(), params)
	if err != nil {
		responses.ErrorJSONResponse(err, errorStatus(err), w, nil)
		return
	}
	responses.SuccessJSONResponse("costs retrieved successfully", costs, http.StatusOK, w)
}

// RestoreDriver undoes a soft delete: POST /admin/driver/{id}/restore.
func (h *DriverHandler) RestoreDriver(w http.ResponseWriter, r *http.Request) {
	id, err := parseIDParam(r, "id")
	if err != nil {
		responses.ErrorJSONResponse(errors.New("invalid driver id"), http.StatusBadRequest, w, nil)
		return
	}
	driver, err := h.service.RestoreDriver(r.Context(), id)
	if err != nil {
		responses.ErrorJSONResponse(err, errorStatus(err), w, nil)
		return
	}
	responses.SuccessJSONResponse("driver restored", driver, http.StatusOK, w)
}
