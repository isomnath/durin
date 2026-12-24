package dependencies

import "github.com/isomnath/durin/controllers"

// Controllers holds the HTTP controllers, built from services.
type Controllers struct {
	Gateway *controllers.GatewayController
	Audit   *controllers.GatewayAuditController
	Refund  *controllers.RefundController
}

func initializeControllers(services *Services, repos *Repositories) *Controllers {
	return &Controllers{
		Gateway: controllers.NewGatewayController(services.Gateway, services.Redactor),
		Audit:   controllers.NewGatewayAuditController(repos.Audit),
		Refund:  controllers.NewRefundController(services.Refunds, services.Redactor),
	}
}
