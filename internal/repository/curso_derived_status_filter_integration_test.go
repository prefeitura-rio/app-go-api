package repository_test

import (
	"context"
	"sort"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/prefeitura-rio/app-go-api/internal/models"
	"github.com/prefeitura-rio/app-go-api/internal/repository"
)

// O filtro de listagem por status derivado (?status=in_progress, finished...) tem
// de devolver exatamente os cursos cujo Curso.DeriveStatus é aquele status, para
// a lista nunca divergir do status que o GET do curso mostra (DEV-961). Gated by
// RUN_REPOSITORY_INTEGRATION.
func TestCursoRepository_List_DerivedStatusFilter_MatchesDeriveStatus_Integration(t *testing.T) {
	db := getDBForIntegration(t)
	if db == nil {
		return
	}
	ctx := context.Background()
	repo := repository.NewCursoRepository(db)

	now := time.Now()
	day := func(offset int) time.Time { return now.AddDate(0, 0, offset) }
	ptr := func(v time.Time) *time.Time { return &v }
	prefix := "[INTEGRATION DEV-961 " + uuid.NewString() + "] "

	location := func(classes ...[2]int) []models.LocationClass {
		schedules := make([]models.CourseSchedule, 0, len(classes))
		for _, c := range classes {
			schedules = append(schedules, models.CourseSchedule{
				Vacancies:      10,
				ClassStartDate: day(c[0]),
				ClassEndDate:   day(c[1]),
				ClassTime:      "09h-12h",
				ClassDays:      "Seg",
			})
		}
		return []models.LocationClass{{Address: "Rua Sintética, 1", Neighborhood: "Centro", Schedules: schedules}}
	}
	remote := func(classes ...[2]int) *models.RemoteClass {
		schedules := make([]models.RemoteSchedule, 0, len(classes))
		for _, c := range classes {
			schedules = append(schedules, models.RemoteSchedule{
				Vacancies:      10,
				ClassStartDate: ptr(day(c[0])),
				ClassEndDate:   ptr(day(c[1])),
			})
		}
		return &models.RemoteClass{Schedules: schedules}
	}

	scenarios := []struct {
		name       string
		modalidade models.Modalidade
		enrollFrom *time.Time
		enrollTo   *time.Time
		locations  []models.LocationClass
		remote     *models.RemoteClass
		want       models.StatusCurso
	}{
		{"presencial aulas em andamento", models.ModalidadePresencial, ptr(day(-30)), ptr(day(-10)), location([2]int{-5, 5}), nil, models.StatusCursoInProgress},
		{"presencial uma turma encerrada e outra futura", models.ModalidadePresencial, ptr(day(-30)), ptr(day(-25)), location([2]int{-20, -15}, [2]int{5, 10}), nil, models.StatusCursoInProgress},
		{"presencial aulas encerradas", models.ModalidadePresencial, ptr(day(-30)), ptr(day(-25)), location([2]int{-20, -2}), nil, models.StatusCursoFinished},
		{"semipresencial todas as turmas encerradas", models.ModalidadeSemipresencial, ptr(day(-60)), ptr(day(-50)), location([2]int{-40, -30}, [2]int{-20, -10}), nil, models.StatusCursoFinished},
		{"remoto aulas em andamento", models.ModalidadeRemoto, ptr(day(-30)), ptr(day(-10)), nil, remote([2]int{-5, 5}), models.StatusCursoInProgress},
		{"remoto aulas encerradas", models.ModalidadeRemoto, ptr(day(-30)), ptr(day(-25)), nil, remote([2]int{-20, -2}), models.StatusCursoFinished},
		{"livre formação online após inscrições", models.ModalidadeLivreFormacaoOnline, ptr(day(-30)), ptr(day(-1)), nil, nil, models.StatusCursoInProgress},
		{"livre formação online com turma encerrada", models.ModalidadeLivreFormacaoOnline, ptr(day(-30)), ptr(day(-25)), nil, remote([2]int{-20, -2}), models.StatusCursoInProgress},
		{"inscrições abertas com aulas em andamento", models.ModalidadePresencial, ptr(day(-1)), ptr(day(5)), location([2]int{-1, 20}), nil, models.StatusCursoAcceptingEnrollments},
		{"inscrições futuras", models.ModalidadePresencial, ptr(day(5)), ptr(day(10)), location([2]int{15, 20}), nil, models.StatusCursoScheduled},
		{"inscrições encerradas e aulas futuras", models.ModalidadePresencial, ptr(day(-30)), ptr(day(-10)), location([2]int{5, 10}), nil, models.StatusCursoPublished},
		{"inscrições encerradas sem turma", models.ModalidadePresencial, ptr(day(-30)), ptr(day(-10)), nil, nil, models.StatusCursoPublished},
	}

	expected := map[models.StatusCurso][]int{}
	for _, sc := range scenarios {
		curso := &models.Curso{
			Titulo:              prefix + sc.name,
			Modalidade:          sc.modalidade,
			Status:              models.StatusCursoPublished,
			EnrollmentStartDate: sc.enrollFrom,
			EnrollmentEndDate:   sc.enrollTo,
			LocationClasses:     sc.locations,
			RemoteClass:         sc.remote,
		}
		if err := db.Create(curso).Error; err != nil {
			t.Fatalf("criar curso %q: %v", sc.name, err)
		}
		id := curso.ID
		t.Cleanup(func() { deleteDerivedStatusCourse(db, id) })

		saved, err := repo.GetByID(ctx, id)
		if err != nil || saved == nil {
			t.Fatalf("GetByID %q: err=%v saved=%v", sc.name, err, saved)
		}
		if got := saved.DeriveStatus(time.Now()); got != sc.want {
			t.Fatalf("cenário %q: DeriveStatus = %s, o cenário espera %s", sc.name, got, sc.want)
		}
		expected[sc.want] = append(expected[sc.want], id)
	}

	for _, status := range []models.StatusCurso{
		models.StatusCursoInProgress,
		models.StatusCursoFinished,
		models.StatusCursoAcceptingEnrollments,
		models.StatusCursoScheduled,
		models.StatusCursoPublished,
	} {
		t.Run(string(status), func(t *testing.T) {
			filter := map[string]interface{}{
				"status IN":   []string{string(status)},
				"title ILIKE": prefix + "%",
			}
			cursos, total, err := repo.List(ctx, filter, 0, 0)
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			got := make([]int, 0, len(cursos))
			for _, c := range cursos {
				got = append(got, c.ID)
			}
			want := append([]int(nil), expected[status]...)
			sort.Ints(got)
			sort.Ints(want)
			if len(got) != len(want) || total != len(want) {
				t.Fatalf("status=%s: ids %v (total %d), esperado %v", status, got, total, want)
			}
			for i := range got {
				if got[i] != want[i] {
					t.Fatalf("status=%s: ids %v, esperado %v", status, got, want)
				}
			}
		})
	}
}

func deleteDerivedStatusCourse(db *gorm.DB, id int) {
	db.Exec("DELETE FROM remote_schedules WHERE remote_class_id IN (SELECT id FROM remote_classes WHERE curso_id = ?)", id)
	db.Where("curso_id = ?", id).Delete(&models.RemoteClass{})
	db.Exec("DELETE FROM course_schedules WHERE location_id IN (SELECT id FROM location_classes WHERE curso_id = ?)", id)
	db.Where("curso_id = ?", id).Delete(&models.LocationClass{})
	db.Delete(&models.Curso{}, id)
}
