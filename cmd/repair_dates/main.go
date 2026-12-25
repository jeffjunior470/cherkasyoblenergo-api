// repair_dates previews date corrections by default. Applying requires the same
// reviewed report and a new backup path; it is never run on server startup.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"cherkasyoblenergo-api/internal/database"
)

func run(args []string) error {
	flags := flag.NewFlagSet("repair_dates", flag.ContinueOnError)
	dbPath := flags.String("db", "", "existing SQLite database")
	reportPath := flags.String("report", "", "new preview JSON or reviewed JSON when applying")
	backupPath := flags.String("backup", "", "new SQLite backup path, required with -apply")
	apply := flags.Bool("apply", false, "apply exactly the reviewed report after creating a backup")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *dbPath == "" || *reportPath == "" {
		return errors.New("-db and -report are required")
	}
	absolute, err := filepath.Abs(*dbPath)
	if err != nil {
		return err
	}
	if info, err := os.Stat(absolute); err != nil {
		return err
	} else if !info.Mode().IsRegular() {
		return errors.New("database must be an existing regular file")
	}
	mode := "ro"
	if *apply {
		mode = "rw"
	}
	db, err := gorm.Open(sqlite.Open(filepath.ToSlash(absolute)+"?mode="+mode+"&_pragma=busy_timeout(5000)"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		return err
	}
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	defer sqlDB.Close()
	if *apply {
		contents, err := os.ReadFile(*reportPath)
		if err != nil {
			return err
		}
		var reviewed database.DateRepairPlan
		if err := json.Unmarshal(contents, &reviewed); err != nil {
			return err
		}
		if err := database.ApplyDateRepair(db, reviewed, *backupPath); err != nil {
			return err
		}
		if len(reviewed.Changes) == 0 {
			fmt.Println("No date corrections needed; no backup created.")
		} else {
			fmt.Printf("Applied %d date corrections. Backup: %s\n", len(reviewed.Changes), *backupPath)
		}
		return nil
	}
	plan, err := database.PlanDateRepair(db)
	if err != nil {
		return err
	}
	output, err := json.MarshalIndent(plan, "", "  ")
	if err != nil {
		return err
	}
	file, err := os.OpenFile(*reportPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(append(output, '\n'))
	closeErr := file.Close()
	if writeErr != nil {
		return writeErr
	}
	if closeErr != nil {
		return closeErr
	}
	fmt.Printf("Preview: %d changes, %d skipped. Review %s before applying.\n", len(plan.Changes), len(plan.Skipped), *reportPath)
	return nil
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
