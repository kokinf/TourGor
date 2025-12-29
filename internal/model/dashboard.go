package model

// DashboardStats — статистика для админки
type DashboardStats struct {
	ActiveTours   int `json:"active_tours"`
	TotalBookings int `json:"total_bookings"`
	ManagerCount  int `json:"manager_count"`
}
