package webapi

import (
	"net/http"

	"github.com/chrissnell/graywolf/pkg/webapi/dto"
)

// listCannedMessages returns the operator's canned messages.
//
// @Summary  List canned messages
// @Tags     messages
// @ID       listCannedMessages
// @Produce  json
// @Success  200 {object} dto.CannedMessages
// @Failure  500 {object} webtypes.ErrorResponse
// @Security CookieAuth
// @Router   /messages/canned [get]
func (s *Server) listCannedMessages(w http.ResponseWriter, r *http.Request) {
	texts, err := s.store.ListCannedMessages(r.Context())
	if err != nil {
		s.internalError(w, r, "list canned messages", err)
		return
	}
	writeJSON(w, http.StatusOK, dto.CannedMessages{Messages: texts})
}

// putCannedMessages replaces the whole canned message list.
//
// @Summary  Replace canned messages
// @Tags     messages
// @ID       putCannedMessages
// @Accept   json
// @Produce  json
// @Param    body body     dto.CannedMessages true "Whole list, in display order"
// @Success  200  {object} dto.CannedMessages
// @Failure  400  {object} webtypes.ErrorResponse
// @Failure  500  {object} webtypes.ErrorResponse
// @Security CookieAuth
// @Router   /messages/canned [put]
func (s *Server) putCannedMessages(w http.ResponseWriter, r *http.Request) {
	req, err := decodeJSON[dto.CannedMessages](r)
	if err != nil {
		badRequest(w, err.Error())
		return
	}
	if err := req.Normalize(); err != nil {
		badRequest(w, err.Error())
		return
	}
	if err := s.store.ReplaceCannedMessages(r.Context(), req.Messages); err != nil {
		s.internalError(w, r, "save canned messages", err)
		return
	}
	writeJSON(w, http.StatusOK, req)
}
