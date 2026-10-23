package micro_test

import (
	"fmt"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	amv1 "github.com/openshift-online/ocm-sdk-go/accountsmgmt/v1"
	cmv1 "github.com/openshift-online/ocm-sdk-go/clustersmgmt/v1"
	"github.com/openshift/configuration-anomaly-detection/pkg/executor"
	"github.com/openshift/configuration-anomaly-detection/pkg/logging"
	"github.com/openshift/configuration-anomaly-detection/pkg/micro"
	"github.com/openshift/configuration-anomaly-detection/pkg/notewriter"
	ocmmock "github.com/openshift/configuration-anomaly-detection/pkg/ocm/mock"
	"github.com/openshift/configuration-anomaly-detection/pkg/testutil"
	"go.uber.org/mock/gomock"
)

// bannedAccount returns an OCM account banned with code and description.
func bannedAccount(code, description string) *amv1.Account {
	account, err := amv1.NewAccount().
		ID("user-1").
		Banned(true).
		BanCode(code).
		BanDescription(description).
		Build()
	Expect(err).NotTo(HaveOccurred(), "building the banned test account should succeed")
	return account
}

// unbannedAccount returns an OCM account that is not banned.
func unbannedAccount() *amv1.Account {
	account, err := amv1.NewAccount().ID("user-1").Banned(false).Build()
	Expect(err).NotTo(HaveOccurred(), "building the unbanned test account should succeed")
	return account
}

var _ = Describe("CheckBan", func() {
	var notes *notewriter.NoteWriter

	BeforeEach(func() {
		logging.InitLogger("fatal", "", "")
		notes = notewriter.New("test", logging.RawLogger)
	})

	When("user is not banned", func() {
		It("should return not Done without actions and note that the user is not banned", func() {
			result := micro.CheckBan(unbannedAccount(), notes)
			Expect(result.Done).To(BeFalse(), "an unbanned user should not stop the investigation")
			Expect(result.Actions).To(BeEmpty(), "an unbanned user should produce no actions")
			Expect(notes.String()).To(ContainSubstring("not banned"), "notes should record that the user is not banned")
		})
	})

	When("user is banned due to export control", func() {
		It("should return Done with ban info, escalate only, and note the export control ban", func() {
			result := micro.CheckBan(bannedAccount("export_control_compliance", "Export control violation"), notes)
			Expect(result.Done).To(BeTrue(), "an export control ban should be a terminal finding")
			Expect(result.Value.Code).To(Equal("export_control_compliance"), "Value should carry the ban code")
			Expect(result.Value.Description).To(Equal("Export control violation"), "Value should carry the ban description")
			Expect(testutil.HasActionType(result.Actions, string(executor.ActionTypeEscalateIncident))).
				To(BeTrue(), "an export control ban should escalate")
			Expect(testutil.HasActionType(result.Actions, string(executor.ActionTypeSilenceIncident))).
				To(BeFalse(), "an export control ban should not silence the incident")
			Expect(testutil.HasActionType(result.Actions, string(executor.ActionTypeServiceLog))).
				To(BeFalse(), "an export control ban should not send a service log")
			Expect(notes.String()).To(ContainSubstring("export control"), "notes should mention the export control ban")
		})
	})

	When("user is banned for other reasons", func() {
		It("should return Done with ban info, a service log and an escalation, and note the ban", func() {
			result := micro.CheckBan(bannedAccount("terms_and_conditions", "Terms violation"), notes)
			Expect(result.Done).To(BeTrue(), "a ban should be a terminal finding")
			Expect(result.Value.Code).To(Equal("terms_and_conditions"), "Value should carry the ban code")
			Expect(result.Value.Description).To(Equal("Terms violation"), "Value should carry the ban description")
			Expect(testutil.HasActionType(result.Actions, string(executor.ActionTypeServiceLog))).
				To(BeTrue(), "a non-export-control ban should send a service log")
			Expect(testutil.HasActionType(result.Actions, string(executor.ActionTypeEscalateIncident))).
				To(BeTrue(), "a non-export-control ban should escalate")
			Expect(testutil.HasActionType(result.Actions, string(executor.ActionTypeSilenceIncident))).
				To(BeFalse(), "a ban should not silence the incident")
			Expect(notes.String()).To(ContainSubstring("terms_and_conditions"), "notes should name the ban code")
			Expect(notes.String()).To(ContainSubstring("Service Log"), "notes should mention the service log")
		})
	})
})

var _ = Describe("BannedUser", func() {
	var (
		mockCtrl  *gomock.Controller
		ocmClient *ocmmock.MockClient
		cluster   *cmv1.Cluster
		notes     *notewriter.NoteWriter
	)

	BeforeEach(func() {
		logging.InitLogger("fatal", "", "")
		mockCtrl = gomock.NewController(GinkgoT())
		ocmClient = ocmmock.NewMockClient(mockCtrl)
		var err error
		cluster, err = cmv1.NewCluster().ID("test-id").Build()
		Expect(err).NotTo(HaveOccurred(), "building the test cluster should succeed")
		notes = notewriter.New("test", logging.RawLogger)
	})

	AfterEach(func() {
		mockCtrl.Finish()
	})

	When("user is banned due to export control", func() {
		It("should return Done and escalate without silencing", func() {
			ocmClient.EXPECT().GetCreatorFromCluster(gomock.Any()).
				Return(bannedAccount("export_control_compliance", "Export control"), nil)

			result, err := micro.BannedUser(ocmClient, cluster, notes)
			Expect(err).NotTo(HaveOccurred(), "BannedUser should not return an error for a detected ban")
			Expect(result.Done).To(BeTrue(), "an export control ban should be a terminal finding")
			Expect(testutil.HasActionType(result.Actions, string(executor.ActionTypeEscalateIncident))).
				To(BeTrue(), "an export control ban should escalate")
			Expect(testutil.HasActionType(result.Actions, string(executor.ActionTypeSilenceIncident))).
				To(BeFalse(), "an export control ban should not silence the incident")
		})
	})

	When("user is banned for other reasons", func() {
		It("should return Done with a service log and an escalation, without silencing", func() {
			ocmClient.EXPECT().GetCreatorFromCluster(gomock.Any()).
				Return(bannedAccount("terms_and_conditions", "Terms violation"), nil)

			result, err := micro.BannedUser(ocmClient, cluster, notes)
			Expect(err).NotTo(HaveOccurred(), "BannedUser should not return an error for a detected ban")
			Expect(result.Done).To(BeTrue(), "a ban should be a terminal finding")
			Expect(testutil.HasActionType(result.Actions, string(executor.ActionTypeServiceLog))).
				To(BeTrue(), "a non-export-control ban should send a service log")
			Expect(testutil.HasActionType(result.Actions, string(executor.ActionTypeEscalateIncident))).
				To(BeTrue(), "a non-export-control ban should escalate")
			Expect(testutil.HasActionType(result.Actions, string(executor.ActionTypeSilenceIncident))).
				To(BeFalse(), "a ban should not silence the incident")
		})
	})

	When("GetCreatorFromCluster fails", func() {
		It("should return the underlying error", func() {
			ocmClient.EXPECT().GetCreatorFromCluster(gomock.Any()).Return(nil, fmt.Errorf("connection timeout"))

			_, err := micro.BannedUser(ocmClient, cluster, notes)
			Expect(err).To(HaveOccurred(), "BannedUser should propagate OCM failures")
			Expect(err.Error()).To(ContainSubstring("connection timeout"), "the error should wrap the OCM failure")
		})
	})

	When("user is not banned", func() {
		It("should return not Done and note that the user is not banned", func() {
			ocmClient.EXPECT().GetCreatorFromCluster(gomock.Any()).Return(unbannedAccount(), nil)

			result, err := micro.BannedUser(ocmClient, cluster, notes)
			Expect(err).NotTo(HaveOccurred(), "BannedUser should not return an error for an unbanned user")
			Expect(result.Done).To(BeFalse(), "an unbanned user should not stop the investigation")
			Expect(notes.String()).To(ContainSubstring("not banned"), "notes should record that the user is not banned")
		})
	})
})
