package httpapi

// Owned by the trips work: src/app/api/trips/**, /api/join,
// /api/account/export and DELETE /api/auth/me, over src/lib/store.ts
// (ported into internal/store, next to the core's access.go).
//
// The handlers live in the trips_*.go files of this package:
//
//	trips_trip.go    listTrips, createTrip, getTrip, updateTrip, deleteTrip
//	trips_money.go   addExpense, updateExpense, deleteExpense, addPayment, deletePayment
//	trips_social.go  listComments, addComment, deleteComment, claimCandidates, claimMember,
//	                 tripActivity, tripPayTo, createInvite, joinTrip, StoreInvites
//	trips_export.go  exportTrip, exportAccount, deleteMe
//	trips_jsvalue.go the JavaScript semantics the routes depend on

import (
	"sync"

	"github.com/Ulzuhan/tabup/internal/store"
)

// tripsState is the trips domain's state on the Server.
type tripsState struct {
	// mu makes each trip request atomic, as Node's single thread did; see
	// store.Mutex. Shared with StoreInvites through the database handle.
	mu *sync.RWMutex
}

// initTrips runs once in New, before any route is served.
func (s *Server) initTrips() error {
	s.trips.mu = store.Mutex(s.db)
	return nil
}
