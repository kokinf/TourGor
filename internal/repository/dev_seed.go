package repository

import (
	"context"
	"time"

	"github.com/google/uuid"
)

// Seed создаёт синтетические данные и не перезаписывает существующие аккаунты
func (r *ProductRepository) Seed(ctx context.Context, passwordHash string, now time.Time) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(745189003)"); err != nil {
		return err
	}
	var exists bool
	if err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM users WHERE email_normalized IN ('admin@synthetic.test','manager@synthetic.test','client@synthetic.test'))").Scan(&exists); err != nil {
		return err
	}
	if exists {
		return &Conflict{"seed_already_exists"}
	}
	ids := map[string]uuid.UUID{}
	for _, role := range []string{"admin", "manager", "client"} {
		id := uuid.New()
		ids[role] = id
		if err = required(tx.ExecContext(ctx, `INSERT INTO users(id,email,password_hash,full_name,role) VALUES($1,$2,$3,$4,$5)`, id, role+"@synthetic.test", passwordHash, "Демо "+role+" (синтетические данные)", role)); err != nil {
			return err
		}
	}
	for _, name := range []string{"Синтетический пассажир Анна", "Синтетический пассажир Иван"} {
		if err = required(tx.ExecContext(ctx, `INSERT INTO passengers(user_id,full_name,birth_date,citizenship) VALUES($1,$2,'2000-01-01','Россия')`, ids["client"], name)); err != nil {
			return err
		}
	}
	for i, item := range []struct {
		title, kind, country, city string
		price                      int64
	}{{"Экскурсионные выходные в Казани", "excursion", "Россия", "Казань", 1990000}, {"Морское путешествие в Сочи", "beach", "Россия", "Сочи", 6890000}, {"Горные маршруты Красной Поляны", "ski", "Россия", "Красная Поляна", 23456789}} {
		id := uuid.New()
		if err = required(tx.ExecContext(ctx, `INSERT INTO tours(id,title,description,country,city,price,tour_type,image_url,included,excluded) VALUES($1,$2,$3,$4,$5,0,$6,'/static/images/tour-placeholder.svg','["Программа маршрута","Сопровождение группы"]','["Расходы вне программы"]')`, id, item.title, "Синтетический выезд для проверки TourGor. Не является предложением реального туристического продукта.", item.country, item.city, item.kind)); err != nil {
			return err
		}
		for j := range 2 {
			start := now.AddDate(0, 0, 10+i*7+j*21)
			end := start.AddDate(0, 0, 2)
			if err = required(tx.ExecContext(ctx, `INSERT INTO tour_departures(tour_id,starts_on,ends_on,capacity,unit_price_minor) VALUES($1,$2,$3,8,$4)`, id, start.Format("2006-01-02"), end.Format("2006-01-02"), item.price+int64(j)*100000)); err != nil {
				return err
			}
		}
	}
	if err = audit(ctx, tx, ids["admin"], "development.seeded", "user", ids["admin"], "Explicit synthetic dev seed", ""); err != nil {
		return err
	}
	return tx.Commit()
}
