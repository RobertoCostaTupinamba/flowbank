// Package identity atende cadastro, entrada, sessões, senha e segundo fator.
package identity

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	"flowbank/core/internal/adminapi"
	"flowbank/core/internal/appapi"
	"flowbank/core/internal/web"
)

// AppHandler tem as operações do cliente.
type AppHandler struct{}

// NewAppHandler é chamado uma vez, ao iniciar o processo. Um erro impede o início.
func NewAppHandler(_ *pgxpool.Pool) (AppHandler, error) { return AppHandler{}, nil }

func (AppHandler) RegisterUser(context.Context, appapi.RegisterUserRequestObject) (appapi.RegisterUserResponseObject, error) {
	return nil, web.ErrNotImplemented
}

func (AppHandler) Login(context.Context, appapi.LoginRequestObject) (appapi.LoginResponseObject, error) {
	return nil, web.ErrNotImplemented
}

func (AppHandler) Logout(context.Context, appapi.LogoutRequestObject) (appapi.LogoutResponseObject, error) {
	return nil, web.ErrNotImplemented
}

func (AppHandler) LogoutOthers(context.Context, appapi.LogoutOthersRequestObject) (appapi.LogoutOthersResponseObject, error) {
	return nil, web.ErrNotImplemented
}

func (AppHandler) SubmitSecondFactor(context.Context, appapi.SubmitSecondFactorRequestObject) (appapi.SubmitSecondFactorResponseObject, error) {
	return nil, web.ErrNotImplemented
}

func (AppHandler) StepUp(context.Context, appapi.StepUpRequestObject) (appapi.StepUpResponseObject, error) {
	return nil, web.ErrNotImplemented
}

func (AppHandler) GetMe(context.Context, appapi.GetMeRequestObject) (appapi.GetMeResponseObject, error) {
	return nil, web.ErrNotImplemented
}

func (AppHandler) ChangePassword(context.Context, appapi.ChangePasswordRequestObject) (appapi.ChangePasswordResponseObject, error) {
	return nil, web.ErrNotImplemented
}

func (AppHandler) StartSecondFactor(context.Context, appapi.StartSecondFactorRequestObject) (appapi.StartSecondFactorResponseObject, error) {
	return nil, web.ErrNotImplemented
}

func (AppHandler) ConfirmSecondFactor(context.Context, appapi.ConfirmSecondFactorRequestObject) (appapi.ConfirmSecondFactorResponseObject, error) {
	return nil, web.ErrNotImplemented
}

func (AppHandler) RemoveSecondFactor(context.Context, appapi.RemoveSecondFactorRequestObject) (appapi.RemoveSecondFactorResponseObject, error) {
	return nil, web.ErrNotImplemented
}

// AdminHandler tem as operações do administrador.
type AdminHandler struct{}

// NewAdminHandler é chamado uma vez, ao iniciar o processo. Um erro impede o início.
func NewAdminHandler(_ *pgxpool.Pool) (AdminHandler, error) { return AdminHandler{}, nil }

func (AdminHandler) Login(context.Context, adminapi.LoginRequestObject) (adminapi.LoginResponseObject, error) {
	return nil, web.ErrNotImplemented
}

func (AdminHandler) Logout(context.Context, adminapi.LogoutRequestObject) (adminapi.LogoutResponseObject, error) {
	return nil, web.ErrNotImplemented
}

func (AdminHandler) SubmitSecondFactor(context.Context, adminapi.SubmitSecondFactorRequestObject) (adminapi.SubmitSecondFactorResponseObject, error) {
	return nil, web.ErrNotImplemented
}

func (AdminHandler) StepUp(context.Context, adminapi.StepUpRequestObject) (adminapi.StepUpResponseObject, error) {
	return nil, web.ErrNotImplemented
}

func (AdminHandler) GetMe(context.Context, adminapi.GetMeRequestObject) (adminapi.GetMeResponseObject, error) {
	return nil, web.ErrNotImplemented
}

func (AdminHandler) ChangePassword(context.Context, adminapi.ChangePasswordRequestObject) (adminapi.ChangePasswordResponseObject, error) {
	return nil, web.ErrNotImplemented
}
