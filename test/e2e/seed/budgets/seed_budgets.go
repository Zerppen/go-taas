// Copyright 2025 The go-taas Authors
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Command seed_budgets writes settled charge_records rows into the compose
// stack's PostgreSQL so the organization budget e2e suite can exercise the
// over-budget and near-limit states of /admin/budgets.
//
// The project budget page reads each project's consumption through the
// tenancy spend seam, which billing implements by summing charge_records for
// the current UTC month filtered by project_id. The compose stack has no
// inference pipeline to produce those rows, so this seed writes them directly.
// Each invocation replaces the rows for one project so the seed is repeatable.
//
// Usage:
//
//	go run ./test/e2e/seed/budgets/seed_budgets.go \
//	  -org org-e2e-budget-... -spend proj-over:12.00 -spend proj-near:8.50
package main

import (
	"database/sql"
	"flag"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	_ "github.com/jackc/pgx/v5/stdlib"
)

// spendSpec is one project's seeded settled spend.
type spendSpec struct {
	projectID string
	amount    float64
}

// spendSpecs collects repeated -spend project:amount flags.
type spendSpecs []spendSpec

func (s *spendSpecs) String() string {
	parts := make([]string, 0, len(*s))
	for _, item := range *s {
		parts = append(parts, fmt.Sprintf("%s:%g", item.projectID, item.amount))
	}
	return strings.Join(parts, ",")
}

func (s *spendSpecs) Set(value string) error {
	projectID, amountText, ok := strings.Cut(strings.TrimSpace(value), ":")
	if !ok || strings.TrimSpace(projectID) == "" {
		return fmt.Errorf("spend must be projectId:amount, got %q", value)
	}
	amount, err := strconv.ParseFloat(strings.TrimSpace(amountText), 64)
	if err != nil || amount < 0 {
		return fmt.Errorf("spend amount must be a non-negative number, got %q", amountText)
	}
	*s = append(*s, spendSpec{projectID: strings.TrimSpace(projectID), amount: amount})
	return nil
}

func main() {
	dsn := flag.String("dsn", "postgres://taas:taas@postgres:5432/taas?sslmode=disable", "PostgreSQL DSN")
	org := flag.String("org", "org-default", "organization that owns the charge records")
	var spends spendSpecs
	flag.Var(&spends, "spend", "projectId:amount in the billing currency, repeatable")
	flag.Parse()

	if strings.TrimSpace(*org) == "" || len(spends) == 0 {
		log.Fatal("both -org and at least one -spend projectId:amount are required")
	}

	db, err := sql.Open("pgx", *dsn)
	if err != nil {
		log.Fatalf("open: %v", err)
	}
	defer func() { _ = db.Close() }()
	if err := db.Ping(); err != nil {
		log.Fatalf("ping: %v", err)
	}

	periodStart := time.Now().UTC().Truncate(time.Hour)
	for _, item := range spends {
		// Charge records are grouped by (api_key, model, period); derive a
		// stable key per project so repeated runs update the same row group.
		keyID := uuid.NewSHA1(uuid.NameSpaceOID, []byte("budget-"+*org+"-"+item.projectID)).String()
		if _, err := db.Exec(
			`DELETE FROM charge_records WHERE organization_id = $1 AND project_id = $2`,
			*org, item.projectID,
		); err != nil {
			log.Fatalf("clear charge_records for project %s: %v", item.projectID, err)
		}
		if _, err := db.Exec(`
			INSERT INTO charge_records
				(id, organization_id, api_key_id, project_id, model_id, accelerator_type,
				 period_start, period_end, prompt_tokens, completion_tokens,
				 cached_tokens, reasoning_tokens, request_count, amount,
				 currency, tier_index, priced, charged_at)
			VALUES ($1, $2, $3, $4, $5, 'default', $6, $7, 0, 0, 0, 0, 1, $8, 'USD', -1, true, now())`,
			uuid.NewString(), *org, keyID, item.projectID,
			"99999999-9999-9999-9999-999999999999",
			periodStart.Unix(), periodStart.Unix()+3600, item.amount,
		); err != nil {
			log.Fatalf("seed charge_records for project %s: %v", item.projectID, err)
		}
		log.Printf("seeded charge %.2f for project %s in org %s", item.amount, item.projectID, *org)
	}
}
