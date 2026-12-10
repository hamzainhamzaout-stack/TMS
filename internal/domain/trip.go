package domain

import (
	"github.com/google/uuid"
)

type CreateTripParams struct {
	DriverID int32 `json:"driver_id"`
	// Cash handed to the driver for this trip. Typed in; not part of any cost
	// total. The trip's total cost is its fuel + trip expenses.
	DriverAllowance float64   `json:"driver_allowance"`
	ApprovedBy      uuid.UUID `json:"approved_by"`
	ExpenseIDs      []int32   `json:"expense_ids"`
	ClientName      string    `json:"client_name"`
	TotalQuote      float64   `json:"total_quote"`
	PaidAmount      float64   `json:"paid_amount"`
}

type TripExpense struct {
	TripID          int     `json:"trip_id"`
	ExpenseID       int     `json:"expense_id"`
	Cost            float64 `json:"cost"`
	ImageURL        string  `json:"image_url"`
	Remark          string  `json:"remark"`
	TransactionDate MyTime  `json:"transaction_date"`
}

type Transaction struct {
	ID              int     `json:"id"`
	TripID          int     `json:"trip_id"`
	Amount          float64 `json:"amount"`
	Type            string  `json:"type"`
	Method          string  `json:"method"`
	ReceiverID      string  `json:"receiver_id"`
	ReceiverName    string  `json:"receiver_name"`
	Notes           string  `json:"notes"`
	TransactionDate MyTime  `json:"transaction_date"`
}

type MaintenanceAddition struct {
	CarID int32  `json:"car_id"`
	Type  string `json:"type"`
	Name  string `json:"name"`
	// Cost is optional. If set, it becomes the job's first expense.
	Cost        float64 `json:"cost"`
	Description string  `json:"description"`
}

type MaintenanceExpense struct {
	Amount float64 `json:"amount"`
	Method string  `json:"method"`
	Notes  string  `json:"notes"`
}

// MaintenanceExpenseUpdate corrects an expense. Fields left out keep their value.
type MaintenanceExpenseUpdate struct {
	Amount *float64 `json:"amount"`
	Method *string  `json:"method"`
	Notes  *string  `json:"notes"`
}

// MaintenanceUpdate adds an expense to a job, completes the job, or both.
type MaintenanceUpdate struct {
	Expense  *MaintenanceExpense `json:"expense"`
	Complete bool                `json:"complete"`
}

type FinancialSummary struct {
	Revenue      float64        `json:"revenue"`
	Expenses     ExpenseSummary `json:"expenses"`
	NetProfit    float64        `json:"net_profit"`
	ProfitMargin float64        `json:"profit_margin"`
}

type ExpenseSummary struct {
	Maintenance   float64 `json:"maintenance"`
	DriverPayroll float64 `json:"driver_payroll"`
	Fuel          float64 `json:"fuel"`
	TripExpenses  float64 `json:"trip_expenses"`
}

// TripProfitability is what the client paid minus what the trip cost.
type TripProfitability struct {
	TripID       int32   `json:"trip_id"`
	TotalRevenue float64 `json:"total_revenue"` // all income entries
	FuelCost     float64 `json:"fuel_cost"`
	TripExpenses float64 `json:"trip_expenses"`
	TotalCost    float64 `json:"total_cost"` // fuel_cost + trip_expenses
	// TotalExpenses is the same as TotalCost; kept for clients that read it.
	TotalExpenses float64 `json:"total_expenses"`
	NetProfit     float64 `json:"net_profit"` // total_revenue - total_cost
}

// ReturnPayment is money the driver hands back. A negative amount corrects an
// earlier return and needs notes.
type ReturnPayment struct {
	TripID int     `json:"trip_id"`
	Amount float64 `json:"amount"`
	Notes  string  `json:"notes"`
}
