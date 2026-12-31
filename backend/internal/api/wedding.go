package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	apigen "github.com/khensin166/JadiSah-Application/backend/generated/api"
	"github.com/khensin166/JadiSah-Application/backend/internal/models"
	"github.com/khensin166/JadiSah-Application/backend/internal/telemetry"
	"go.opentelemetry.io/otel/attribute"
	"gorm.io/gorm"
)

var nonSlugCharsRe = regexp.MustCompile(`[^a-z0-9-]+`)
var multiDashRe = regexp.MustCompile(`-{2,}`)

const weddingDateLayout = "2006-01-02"

func normalizeSlug(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	s = strings.ReplaceAll(s, " ", "-")
	s = nonSlugCharsRe.ReplaceAllString(s, "-")
	s = multiDashRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if len(s) > 100 {
		s = strings.Trim(s[:100], "-")
	}
	return s
}

func parseWeddingDate(raw *string) (*time.Time, error) {
	if raw == nil {
		return nil, nil
	}
	trimmed := strings.TrimSpace(*raw)
	if trimmed == "" {
		return nil, nil
	}
	parsed, err := time.Parse(weddingDateLayout, trimmed)
	if err != nil {
		return nil, fmt.Errorf("wedding_date must use YYYY-MM-DD format")
	}
	return &parsed, nil
}

func displayPersonName(u models.User) string {
	var parts []string
	if u.FirstName != nil && strings.TrimSpace(*u.FirstName) != "" {
		parts = append(parts, strings.TrimSpace(*u.FirstName))
	}
	if u.LastName != nil && strings.TrimSpace(*u.LastName) != "" {
		parts = append(parts, strings.TrimSpace(*u.LastName))
	}
	if len(parts) > 0 {
		return strings.Join(parts, " ")
	}
	if at := strings.Index(u.Email, "@"); at > 0 {
		return u.Email[:at]
	}
	return u.Email
}

func mapWeddingToAPI(w models.Wedding) apigen.Wedding {
	var dateStr *string
	if w.WeddingDate != nil {
		formatted := w.WeddingDate.Format(weddingDateLayout)
		dateStr = &formatted
	}
	return apigen.Wedding{
		Id:           w.ID,
		CoupleLinkId: w.CoupleLinkID,
		Title:        w.Title,
		BrideName:    w.BrideName,
		GroomName:    w.GroomName,
		WeddingDate:  dateStr,
		VenueName:    w.VenueName,
		Slug:         w.Slug,
		TotalBudget:  w.TotalBudget,
		CreatedAt:    w.CreatedAt,
		UpdatedAt:    w.UpdatedAt,
	}
}

func mapWeddingEventToAPI(e models.WeddingEvent) apigen.WeddingEvent {
	return apigen.WeddingEvent{
		Id:        e.ID,
		WeddingId: e.WeddingID,
		Title:     e.Title,
		StartTime: e.StartTime,
		EndTime:   e.EndTime,
		Location:  e.Location,
		Status:    apigen.WeddingEventStatus(e.Status),
		SortOrder: e.SortOrder,
		CreatedAt: e.CreatedAt,
		UpdatedAt: e.UpdatedAt,
	}
}

func mapChecklistTaskToAPI(t models.ChecklistTask) apigen.ChecklistTask {
	return apigen.ChecklistTask{
		Id:          t.ID,
		WeddingId:   t.WeddingID,
		Title:       t.Title,
		Category:    t.Category,
		DueDate:     t.DueDate,
		IsCompleted: t.IsCompleted,
		CreatedAt:   t.CreatedAt,
		UpdatedAt:   t.UpdatedAt,
	}
}

func (s *Server) isAdminUser(ctx context.Context, userID uuid.UUID) (bool, error) {
	ctx, span := telemetry.StartSpan(ctx, "api.isAdminUser")
	defer span.End()

	var adminCount int64
	err := s.db.WithContext(ctx).Table("user_roles").
		Joins("JOIN roles ON roles.id = user_roles.role_id").
		Where("user_roles.user_id = ? AND roles.name IN ?", userID, []string{"ADMIN", "SUPER_ADMIN"}).
		Count(&adminCount).Error
	if err != nil {
		telemetry.RecordError(span, err)
		return false, err
	}
	return adminCount > 0, nil
}

// resolveWedding resolves the shared wedding workspace for userID (via active CoupleLink or OwnerID).
// When createIfMissing is true and no workspace exists yet, a default workspace is created.
func (s *Server) resolveWedding(ctx context.Context, userID uuid.UUID, createIfMissing bool) (*models.Wedding, error) {
	ctx, span := telemetry.StartSpan(ctx, "api.resolveWedding", attribute.Bool("wedding.create_if_missing", createIfMissing))
	defer span.End()

	db := s.db.WithContext(ctx)

	var coupleLinks []models.CoupleLink
	if err := db.Preload("Requester").Preload("Partner").
		Where("(requester_id = ? OR partner_id = ?) AND status = ?", userID, userID, models.Accepted).
		Limit(1).
		Find(&coupleLinks).Error; err != nil {
		telemetry.RecordError(span, err)
		return nil, err
	}

	var activeLink *models.CoupleLink
	if len(coupleLinks) > 0 {
		activeLink = &coupleLinks[0]
	}

	// 1. If coupled, look up by couple_link_id first, then fallback to either partner's workspace.
	if activeLink != nil {
		var weddings []models.Wedding
		if err := db.Where("couple_link_id = ?", activeLink.ID).Limit(1).Find(&weddings).Error; err != nil {
			telemetry.RecordError(span, err)
			return nil, err
		}
		if len(weddings) > 0 {
			return &weddings[0], nil
		}

		if err := db.Where("owner_id IN ?", []uuid.UUID{activeLink.RequesterID, activeLink.PartnerID}).
			Order("created_at ASC").
			Limit(1).
			Find(&weddings).Error; err != nil {
			telemetry.RecordError(span, err)
			return nil, err
		}
		if len(weddings) > 0 {
			w := weddings[0]
			w.CoupleLinkID = &activeLink.ID
			if err := db.Model(&w).Update("couple_link_id", activeLink.ID).Error; err != nil {
				telemetry.RecordError(span, err)
				return nil, err
			}
			return &w, nil
		}
	} else {
		var weddings []models.Wedding
		if err := db.Where("owner_id = ?", userID).Order("created_at ASC").Limit(1).Find(&weddings).Error; err != nil {
			telemetry.RecordError(span, err)
			return nil, err
		}
		if len(weddings) > 0 {
			return &weddings[0], nil
		}
	}

	if !createIfMissing {
		return nil, nil
	}

	// Build a clean default workspace for the user/couple.
	var owner models.User
	if err := db.First(&owner, "id = ?", userID).Error; err != nil {
		telemetry.RecordError(span, err)
		return nil, err
	}

	brideName := displayPersonName(owner)
	groomName := "Pasangan Anda"
	var coupleLinkID *uuid.UUID
	if activeLink != nil {
		coupleLinkID = &activeLink.ID
		if activeLink.RequesterID == userID {
			groomName = displayPersonName(activeLink.Partner)
		} else {
			groomName = displayPersonName(activeLink.Requester)
		}
	}

	baseSlug := normalizeSlug(brideName)
	if len(baseSlug) < 3 {
		baseSlug = "wedding"
	}
	slug := fmt.Sprintf("%s-%s", baseSlug, userID.String()[:8])

	wedding := models.Wedding{
		OwnerID:      userID,
		CoupleLinkID: coupleLinkID,
		Title:        fmt.Sprintf("The Wedding of %s & %s", brideName, groomName),
		BrideName:    brideName,
		GroomName:    groomName,
		VenueName:    "",
		Slug:         slug,
	}

	if err := db.Create(&wedding).Error; err != nil {
		telemetry.RecordError(span, err)
		return nil, err
	}

	return &wedding, nil
}

// GetMyWedding implements apigen.ServerInterface.
func (s *Server) GetMyWedding(c *gin.Context) {
	userID, ok := s.authenticate(c)
	if !ok {
		return
	}

	ctx, span := telemetry.StartSpan(c.Request.Context(), "api.GetMyWedding")
	defer span.End()

	wedding, err := s.resolveWedding(ctx, userID, false)
	if err != nil {
		telemetry.RecordError(span, err)
		c.JSON(http.StatusInternalServerError, apigen.Error{Message: "failed to retrieve wedding workspace"})
		return
	}

	if wedding == nil {
		isAdmin, adminErr := s.isAdminUser(ctx, userID)
		if adminErr != nil {
			telemetry.RecordError(span, adminErr)
			c.JSON(http.StatusInternalServerError, apigen.Error{Message: "failed to check user role"})
			return
		}
		if isAdmin {
			c.Status(http.StatusNoContent)
			return
		}

		wedding, err = s.resolveWedding(ctx, userID, true)
		if err != nil {
			telemetry.RecordError(span, err)
			c.JSON(http.StatusInternalServerError, apigen.Error{Message: "failed to initialize wedding workspace"})
			return
		}
	}

	c.JSON(http.StatusOK, mapWeddingToAPI(*wedding))
}

// UpsertMyWedding implements apigen.ServerInterface.
func (s *Server) UpsertMyWedding(c *gin.Context) {
	userID, ok := s.authenticate(c)
	if !ok {
		return
	}

	ctx, span := telemetry.StartSpan(c.Request.Context(), "api.UpsertMyWedding")
	defer span.End()
	db := s.db.WithContext(ctx)

	var req apigen.UpsertWeddingRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, apigen.BadRequest{Message: "invalid request body"})
		return
	}

	title := strings.TrimSpace(req.Title)
	brideName := strings.TrimSpace(req.BrideName)
	groomName := strings.TrimSpace(req.GroomName)
	slug := normalizeSlug(req.Slug)

	if title == "" || brideName == "" || groomName == "" {
		c.JSON(http.StatusBadRequest, apigen.BadRequest{Message: "title, bride_name, and groom_name are required"})
		return
	}
	if len(slug) < 3 {
		c.JSON(http.StatusBadRequest, apigen.BadRequest{Message: "slug must contain at least 3 alphanumeric characters"})
		return
	}

	weddingDate, err := parseWeddingDate(req.WeddingDate)
	if err != nil {
		c.JSON(http.StatusBadRequest, apigen.BadRequest{Message: err.Error()})
		return
	}

	venueName := ""
	if req.VenueName != nil {
		venueName = strings.TrimSpace(*req.VenueName)
	}

	span.SetAttributes(attribute.String("wedding.slug", slug))

	existing, err := s.resolveWedding(ctx, userID, false)
	if err != nil {
		telemetry.RecordError(span, err)
		c.JSON(http.StatusInternalServerError, apigen.Error{Message: "failed to resolve wedding workspace"})
		return
	}

	// Ensure slug uniqueness across all other weddings.
	var slugCount int64
	slugQuery := db.Model(&models.Wedding{}).Where("slug = ?", slug)
	if existing != nil {
		slugQuery = slugQuery.Where("id != ?", existing.ID)
	}
	if err := slugQuery.Count(&slugCount).Error; err != nil {
		telemetry.RecordError(span, err)
		c.JSON(http.StatusInternalServerError, apigen.Error{Message: "failed to validate wedding slug"})
		return
	}
	if slugCount > 0 {
		c.JSON(http.StatusConflict, apigen.Conflict{Message: "wedding slug is already in use"})
		return
	}

	if existing == nil {
		var coupleLinks []models.CoupleLink
		if err := db.Where("(requester_id = ? OR partner_id = ?) AND status = ?", userID, userID, models.Accepted).
			Limit(1).
			Find(&coupleLinks).Error; err != nil {
			telemetry.RecordError(span, err)
			c.JSON(http.StatusInternalServerError, apigen.Error{Message: "failed to check couple link"})
			return
		}
		var coupleLinkID *uuid.UUID
		if len(coupleLinks) > 0 {
			id := coupleLinks[0].ID
			coupleLinkID = &id
		}

		created := models.Wedding{
			OwnerID:      userID,
			CoupleLinkID: coupleLinkID,
			Title:        title,
			BrideName:    brideName,
			GroomName:    groomName,
			WeddingDate:  weddingDate,
			VenueName:    venueName,
			Slug:         slug,
		}
		if err := db.Create(&created).Error; err != nil {
			telemetry.RecordError(span, err)
			c.JSON(http.StatusInternalServerError, apigen.Error{Message: "failed to create wedding workspace"})
			return
		}
		c.JSON(http.StatusOK, mapWeddingToAPI(created))
		return
	}

	existing.Title = title
	existing.BrideName = brideName
	existing.GroomName = groomName
	existing.WeddingDate = weddingDate
	existing.VenueName = venueName
	existing.Slug = slug

	if err := db.Save(existing).Error; err != nil {
		telemetry.RecordError(span, err)
		c.JSON(http.StatusInternalServerError, apigen.Error{Message: "failed to update wedding workspace"})
		return
	}

	c.JSON(http.StatusOK, mapWeddingToAPI(*existing))
}

// ListWeddingEvents implements apigen.ServerInterface.
func (s *Server) ListWeddingEvents(c *gin.Context) {
	userID, ok := s.authenticate(c)
	if !ok {
		return
	}

	ctx, span := telemetry.StartSpan(c.Request.Context(), "api.ListWeddingEvents")
	defer span.End()
	db := s.db.WithContext(ctx)

	wedding, err := s.resolveWedding(ctx, userID, false)
	if err != nil {
		telemetry.RecordError(span, err)
		c.JSON(http.StatusInternalServerError, apigen.Error{Message: "failed to resolve wedding workspace"})
		return
	}
	if wedding == nil {
		c.JSON(http.StatusOK, []apigen.WeddingEvent{})
		return
	}

	var events []models.WeddingEvent
	if err := db.Where("wedding_id = ?", wedding.ID).
		Order("sort_order ASC, start_time ASC, created_at ASC").
		Find(&events).Error; err != nil {
		telemetry.RecordError(span, err)
		c.JSON(http.StatusInternalServerError, apigen.Error{Message: "failed to list wedding events"})
		return
	}

	resp := make([]apigen.WeddingEvent, len(events))
	for i, e := range events {
		resp[i] = mapWeddingEventToAPI(e)
	}
	c.JSON(http.StatusOK, resp)
}

// CreateWeddingEvent implements apigen.ServerInterface.
func (s *Server) CreateWeddingEvent(c *gin.Context) {
	userID, ok := s.authenticate(c)
	if !ok {
		return
	}

	ctx, span := telemetry.StartSpan(c.Request.Context(), "api.CreateWeddingEvent")
	defer span.End()
	db := s.db.WithContext(ctx)

	var req apigen.CreateWeddingEventRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, apigen.BadRequest{Message: "invalid request body"})
		return
	}

	title := strings.TrimSpace(req.Title)
	startTime := strings.TrimSpace(req.StartTime)
	endTime := strings.TrimSpace(req.EndTime)
	if title == "" || startTime == "" || endTime == "" {
		c.JSON(http.StatusBadRequest, apigen.BadRequest{Message: "title, start_time, and end_time are required"})
		return
	}

	status := models.EventUpcoming
	if req.Status != nil {
		if !req.Status.Valid() {
			c.JSON(http.StatusBadRequest, apigen.BadRequest{Message: "invalid event status"})
			return
		}
		status = models.WeddingEventStatus(*req.Status)
	}

	location := ""
	if req.Location != nil {
		location = strings.TrimSpace(*req.Location)
	}
	sortOrder := 0
	if req.SortOrder != nil {
		sortOrder = *req.SortOrder
	}

	wedding, err := s.resolveWedding(ctx, userID, true)
	if err != nil {
		telemetry.RecordError(span, err)
		c.JSON(http.StatusInternalServerError, apigen.Error{Message: "failed to resolve wedding workspace"})
		return
	}

	event := models.WeddingEvent{
		WeddingID: wedding.ID,
		Title:     title,
		StartTime: startTime,
		EndTime:   endTime,
		Location:  location,
		Status:    status,
		SortOrder: sortOrder,
	}

	if err := db.Create(&event).Error; err != nil {
		telemetry.RecordError(span, err)
		c.JSON(http.StatusInternalServerError, apigen.Error{Message: "failed to create wedding event"})
		return
	}

	c.JSON(http.StatusCreated, mapWeddingEventToAPI(event))
}

// UpdateWeddingEvent implements apigen.ServerInterface.
func (s *Server) UpdateWeddingEvent(c *gin.Context, eventId apigen.EventId) {
	userID, ok := s.authenticate(c)
	if !ok {
		return
	}

	ctx, span := telemetry.StartSpan(c.Request.Context(), "api.UpdateWeddingEvent")
	defer span.End()
	db := s.db.WithContext(ctx)

	var req apigen.UpdateWeddingEventRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, apigen.BadRequest{Message: "invalid request body"})
		return
	}

	wedding, err := s.resolveWedding(ctx, userID, false)
	if err != nil {
		telemetry.RecordError(span, err)
		c.JSON(http.StatusInternalServerError, apigen.Error{Message: "failed to resolve wedding workspace"})
		return
	}
	if wedding == nil {
		c.JSON(http.StatusNotFound, apigen.NotFound{Message: "wedding event not found"})
		return
	}

	var event models.WeddingEvent
	if err := db.Where("id = ? AND wedding_id = ?", eventId, wedding.ID).First(&event).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, apigen.NotFound{Message: "wedding event not found"})
			return
		}
		telemetry.RecordError(span, err)
		c.JSON(http.StatusInternalServerError, apigen.Error{Message: "failed to retrieve wedding event"})
		return
	}

	if req.Title != nil {
		trimmed := strings.TrimSpace(*req.Title)
		if trimmed == "" {
			c.JSON(http.StatusBadRequest, apigen.BadRequest{Message: "title cannot be empty"})
			return
		}
		event.Title = trimmed
	}
	if req.StartTime != nil {
		trimmed := strings.TrimSpace(*req.StartTime)
		if trimmed == "" {
			c.JSON(http.StatusBadRequest, apigen.BadRequest{Message: "start_time cannot be empty"})
			return
		}
		event.StartTime = trimmed
	}
	if req.EndTime != nil {
		trimmed := strings.TrimSpace(*req.EndTime)
		if trimmed == "" {
			c.JSON(http.StatusBadRequest, apigen.BadRequest{Message: "end_time cannot be empty"})
			return
		}
		event.EndTime = trimmed
	}
	if req.Location != nil {
		event.Location = strings.TrimSpace(*req.Location)
	}
	if req.Status != nil {
		if !req.Status.Valid() {
			c.JSON(http.StatusBadRequest, apigen.BadRequest{Message: "invalid event status"})
			return
		}
		event.Status = models.WeddingEventStatus(*req.Status)
	}
	if req.SortOrder != nil {
		event.SortOrder = *req.SortOrder
	}

	if err := db.Save(&event).Error; err != nil {
		telemetry.RecordError(span, err)
		c.JSON(http.StatusInternalServerError, apigen.Error{Message: "failed to update wedding event"})
		return
	}

	c.JSON(http.StatusOK, mapWeddingEventToAPI(event))
}

// DeleteWeddingEvent implements apigen.ServerInterface.
func (s *Server) DeleteWeddingEvent(c *gin.Context, eventId apigen.EventId) {
	userID, ok := s.authenticate(c)
	if !ok {
		return
	}

	ctx, span := telemetry.StartSpan(c.Request.Context(), "api.DeleteWeddingEvent")
	defer span.End()
	db := s.db.WithContext(ctx)

	wedding, err := s.resolveWedding(ctx, userID, false)
	if err != nil {
		telemetry.RecordError(span, err)
		c.JSON(http.StatusInternalServerError, apigen.Error{Message: "failed to resolve wedding workspace"})
		return
	}
	if wedding == nil {
		c.JSON(http.StatusNotFound, apigen.NotFound{Message: "wedding event not found"})
		return
	}

	result := db.Where("id = ? AND wedding_id = ?", eventId, wedding.ID).Delete(&models.WeddingEvent{})
	if result.Error != nil {
		telemetry.RecordError(span, result.Error)
		c.JSON(http.StatusInternalServerError, apigen.Error{Message: "failed to delete wedding event"})
		return
	}
	if result.RowsAffected == 0 {
		c.JSON(http.StatusNotFound, apigen.NotFound{Message: "wedding event not found"})
		return
	}

	c.Status(http.StatusNoContent)
}

// ListChecklistTasks implements apigen.ServerInterface.
func (s *Server) ListChecklistTasks(c *gin.Context) {
	userID, ok := s.authenticate(c)
	if !ok {
		return
	}

	ctx, span := telemetry.StartSpan(c.Request.Context(), "api.ListChecklistTasks")
	defer span.End()
	db := s.db.WithContext(ctx)

	wedding, err := s.resolveWedding(ctx, userID, false)
	if err != nil {
		telemetry.RecordError(span, err)
		c.JSON(http.StatusInternalServerError, apigen.Error{Message: "failed to resolve wedding workspace"})
		return
	}
	if wedding == nil {
		c.JSON(http.StatusOK, []apigen.ChecklistTask{})
		return
	}

	var tasks []models.ChecklistTask
	if err := db.Where("wedding_id = ?", wedding.ID).
		Order("created_at DESC").
		Find(&tasks).Error; err != nil {
		telemetry.RecordError(span, err)
		c.JSON(http.StatusInternalServerError, apigen.Error{Message: "failed to list checklist tasks"})
		return
	}

	resp := make([]apigen.ChecklistTask, len(tasks))
	for i, t := range tasks {
		resp[i] = mapChecklistTaskToAPI(t)
	}
	c.JSON(http.StatusOK, resp)
}

// CreateChecklistTask implements apigen.ServerInterface.
func (s *Server) CreateChecklistTask(c *gin.Context) {
	userID, ok := s.authenticate(c)
	if !ok {
		return
	}

	ctx, span := telemetry.StartSpan(c.Request.Context(), "api.CreateChecklistTask")
	defer span.End()
	db := s.db.WithContext(ctx)

	var req apigen.CreateChecklistTaskRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, apigen.BadRequest{Message: "invalid request body"})
		return
	}

	title := strings.TrimSpace(req.Title)
	if title == "" {
		c.JSON(http.StatusBadRequest, apigen.BadRequest{Message: "title is required"})
		return
	}

	category := "Umum"
	if req.Category != nil && strings.TrimSpace(*req.Category) != "" {
		category = strings.TrimSpace(*req.Category)
	}
	dueDate := ""
	if req.DueDate != nil {
		dueDate = strings.TrimSpace(*req.DueDate)
	}
	isCompleted := false
	if req.IsCompleted != nil {
		isCompleted = *req.IsCompleted
	}

	wedding, err := s.resolveWedding(ctx, userID, true)
	if err != nil {
		telemetry.RecordError(span, err)
		c.JSON(http.StatusInternalServerError, apigen.Error{Message: "failed to resolve wedding workspace"})
		return
	}

	task := models.ChecklistTask{
		WeddingID:   wedding.ID,
		Title:       title,
		Category:    category,
		DueDate:     dueDate,
		IsCompleted: isCompleted,
	}

	if err := db.Create(&task).Error; err != nil {
		telemetry.RecordError(span, err)
		c.JSON(http.StatusInternalServerError, apigen.Error{Message: "failed to create checklist task"})
		return
	}

	c.JSON(http.StatusCreated, mapChecklistTaskToAPI(task))
}

// UpdateChecklistTask implements apigen.ServerInterface.
func (s *Server) UpdateChecklistTask(c *gin.Context, taskId apigen.TaskId) {
	userID, ok := s.authenticate(c)
	if !ok {
		return
	}

	ctx, span := telemetry.StartSpan(c.Request.Context(), "api.UpdateChecklistTask")
	defer span.End()
	db := s.db.WithContext(ctx)

	var req apigen.UpdateChecklistTaskRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, apigen.BadRequest{Message: "invalid request body"})
		return
	}

	wedding, err := s.resolveWedding(ctx, userID, false)
	if err != nil {
		telemetry.RecordError(span, err)
		c.JSON(http.StatusInternalServerError, apigen.Error{Message: "failed to resolve wedding workspace"})
		return
	}
	if wedding == nil {
		c.JSON(http.StatusNotFound, apigen.NotFound{Message: "checklist task not found"})
		return
	}

	var task models.ChecklistTask
	if err := db.Where("id = ? AND wedding_id = ?", taskId, wedding.ID).First(&task).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, apigen.NotFound{Message: "checklist task not found"})
			return
		}
		telemetry.RecordError(span, err)
		c.JSON(http.StatusInternalServerError, apigen.Error{Message: "failed to retrieve checklist task"})
		return
	}

	if req.Title != nil {
		trimmed := strings.TrimSpace(*req.Title)
		if trimmed == "" {
			c.JSON(http.StatusBadRequest, apigen.BadRequest{Message: "title cannot be empty"})
			return
		}
		task.Title = trimmed
	}
	if req.Category != nil && strings.TrimSpace(*req.Category) != "" {
		task.Category = strings.TrimSpace(*req.Category)
	}
	if req.DueDate != nil {
		task.DueDate = strings.TrimSpace(*req.DueDate)
	}
	if req.IsCompleted != nil {
		task.IsCompleted = *req.IsCompleted
	}

	if err := db.Save(&task).Error; err != nil {
		telemetry.RecordError(span, err)
		c.JSON(http.StatusInternalServerError, apigen.Error{Message: "failed to update checklist task"})
		return
	}

	c.JSON(http.StatusOK, mapChecklistTaskToAPI(task))
}

// DeleteChecklistTask implements apigen.ServerInterface.
func (s *Server) DeleteChecklistTask(c *gin.Context, taskId apigen.TaskId) {
	userID, ok := s.authenticate(c)
	if !ok {
		return
	}

	ctx, span := telemetry.StartSpan(c.Request.Context(), "api.DeleteChecklistTask")
	defer span.End()
	db := s.db.WithContext(ctx)

	wedding, err := s.resolveWedding(ctx, userID, false)
	if err != nil {
		telemetry.RecordError(span, err)
		c.JSON(http.StatusInternalServerError, apigen.Error{Message: "failed to resolve wedding workspace"})
		return
	}
	if wedding == nil {
		c.JSON(http.StatusNotFound, apigen.NotFound{Message: "checklist task not found"})
		return
	}

	result := db.Where("id = ? AND wedding_id = ?", taskId, wedding.ID).Delete(&models.ChecklistTask{})
	if result.Error != nil {
		telemetry.RecordError(span, result.Error)
		c.JSON(http.StatusInternalServerError, apigen.Error{Message: "failed to delete checklist task"})
		return
	}
	if result.RowsAffected == 0 {
		c.JSON(http.StatusNotFound, apigen.NotFound{Message: "checklist task not found"})
		return
	}

	c.Status(http.StatusNoContent)
}
