package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/midnight/midnight/pkg/orailtypes"
)

type inventoryBatchSpy struct {
	OperationStore
	batches [][]orailtypes.ID
	fail    bool
}

func (s *inventoryBatchSpy) inventoryEvents(_ context.Context, ids []orailtypes.ID) (map[orailtypes.ID][]OperationEvent, error) {
	s.batches = append(s.batches, append([]orailtypes.ID(nil), ids...))
	if s.fail {
		return nil, errors.New("private database diagnostic")
	}
	out := make(map[orailtypes.ID][]OperationEvent)
	for _, id := range ids {
		out[id] = []OperationEvent{{Message: dashboardTemplateDeployEventMessage(string(id), "svc_app")}}
	}
	return out, nil
}

func TestInventoryBatchesOnlyDeploysAndKeepsNewestAcrossBatches(t *testing.T) {
	spy := &inventoryBatchSpy{}
	store := newPublishingOperationStore(&ObservedOperationStore{OperationStore: spy}, newOperationStreamHub())
	var operations []orailtypes.Operation
	for i := 0; i < 130; i++ {
		operations = append(operations, orailtypes.Operation{ID: orailtypes.ID(fmt.Sprintf("op_%03d", i)), Kind: "deploy"})
	}
	operations = append(operations, orailtypes.Operation{ID: "op_other", Kind: "backup"})
	got, err := dashboardRuntimeServiceMetadataByService(context.Background(), store, operations)
	if err != nil || len(spy.batches) != 3 || len(got) != 1 || got["svc_app"].OperationID != "op_129" {
		t.Fatalf("inventory=%+v batches=%d err=%v", got, len(spy.batches), err)
	}
	for n, size := range []int{64, 64, 2} {
		if len(spy.batches[n]) != size {
			t.Fatalf("batch %d has %d IDs, want %d", n, len(spy.batches[n]), size)
		}
		for i, id := range spy.batches[n] {
			if want := operations[n*64+i].ID; id != want {
				t.Fatalf("batch %d item %d = %s, want %s", n, i, id, want)
			}
		}
	}
}

func TestInventoryReportsEventReadFailureWithoutLeakingDetails(t *testing.T) {
	store := &inventoryBatchSpy{OperationStore: NewMemoryOperationStore(), fail: true}
	if _, err := CreateQueuedOperation(context.Background(), store, "deploy"); err != nil {
		t.Fatal(err)
	}
	resources := NewMemoryResourceStore()
	handler := dashboardRuntimeInventoryHandler(resources, resources, store, nil, nil)
	rr := httptest.NewRecorder()
	handler.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1alpha/dashboard/runtime-inventory", nil))
	if rr.Code != http.StatusInternalServerError || strings.Contains(rr.Body.String(), "private database diagnostic") {
		t.Fatalf("status=%d body=%s", rr.Code, rr.Body)
	}
}
