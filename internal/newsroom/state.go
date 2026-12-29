package newsroom

import (
	"time"

	"github.com/yusefmosiah/go-choir/internal/editorial"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

type deskState struct {
	id            string
	slug          string
	label         string
	policy        BeatPolicy
	topicEntities map[string]bool
	incidents     map[string]*incidentState
	incidentOrder []string
	decisions     []DecisionRecord
	openQuestions []OpenQuestion
	lessons       []LessonRecord
	forecastIDs   []string
}

type incidentState struct {
	id             string
	outcomeEventID string
	beatID         string
	beatSlug       string
	desk           *deskState
	title          string
	entities       []string
	tokens         map[string]bool
	captures       []string
	captureSet     map[string]bool
	accounted      map[string]bool
	publishers     []string
	publisherSet   map[string]bool
	corrections    []string
	beliefs        []BeliefRecord
	disputes       []DisputedFact
	openQuestions  []OpenQuestion
	decisions      []DecisionRecord
	priorDecisions []DecisionRecord
	revisionIDs    []string
	publicationIDs []string
	nominationIDs  []string
	researchIDs    []string
	publicationID  string
	revisionSeq    int
	currentTitle   string
	currentBody    string
	currentAngle   string
	citations      []string
	citedSet       map[string]bool
	lastRevisionID string
	lastRevisionEv string
	firstAt        time.Time
	lastAt         time.Time
	lastCaptureID  string
	questionOpen   bool
	challengeSent  bool
	nominationOpen bool
}

type captureState struct {
	observedAt     time.Time // batch admitting this annotation, even for a delayed delivery
	delivery       Delivery
	captureID      string
	digest         string
	sourceID       string
	outcomeEventID string
	incidentID     string
	beatID         string
	beatSlug       string
	sourceKey      string
	deliveredAt    time.Time
	availableAt    time.Time
}

type batchDesk struct {
	deskID               string
	evidence             []string
	changedIncidents     []string
	changedSet           map[string]bool
	matchedPredictionIDs []string
	matchedSet           map[string]bool
	reasons              []string
	actions              []string
}

func (b *batchDesk) addEvidence(captureID string) {
	if captureID == "" {
		return
	}
	for _, e := range b.evidence {
		if e == captureID {
			return
		}
	}
	b.evidence = append(b.evidence, captureID)
}

func (b *batchDesk) addIncident(id string) {
	if id == "" {
		return
	}
	if b.changedSet == nil {
		b.changedSet = map[string]bool{}
	}
	if !b.changedSet[id] {
		b.changedSet[id] = true
		b.changedIncidents = append(b.changedIncidents, id)
	}
}

func (b *batchDesk) addMatch(predictionID string) {
	if predictionID == "" {
		return
	}
	if b.matchedSet == nil {
		b.matchedSet = map[string]bool{}
	}
	if !b.matchedSet[predictionID] {
		b.matchedSet[predictionID] = true
		b.matchedPredictionIDs = append(b.matchedPredictionIDs, predictionID)
	}
}

type batchState struct {
	batch       Batch
	at          time.Time
	changes     map[string]*batchDesk
	changeOrder []string
	questions   []pendingQuestion
}

type pendingQuestion struct {
	sourceID     string
	deliveryID   string
	captureID    string
	incidentID   string
	deskID       string
	deskSlug     string
	at           time.Time
	questionKeys []string
	reason       string
}

func (bs *batchState) deskChange(deskID string) *batchDesk {
	if bs.changes == nil {
		bs.changes = map[string]*batchDesk{}
	}
	if d, ok := bs.changes[deskID]; ok {
		return d
	}
	d := &batchDesk{deskID: deskID}
	bs.changes[deskID] = d
	bs.changeOrder = append(bs.changeOrder, deskID)
	return d
}

type prominenceEntry struct {
	eventID       string
	docID         string
	publicationID string
	revisionID    string
	horizonHours  int
	createdAt     time.Time
}

type editionWitnessState struct {
	head       uint64
	headDigest string
	opts       editorial.WitnessOptions
	overlayRaw []byte
	overlaySHA string
	overlayMod time.Time
}

type frontState struct {
	deskID           string
	seenNomination   map[string]bool
	pending          []string
	pendingSet       map[string]bool
	inbox            []string
	lastNominationID string
	nominationByID   map[string]NominationRecord
	reconciliations  []ReconciliationRecord
	// Derived from the append-only reconciliations. Rebuild once on cold replay.
	selectedByPublication  map[string]ReconciliationRecord
	indexedReconciliations int
	challenges             []ChallengeRecord
	commissions            []CommissionRecord
	editions               []string
	predictions            []string
	lessons                []LessonRecord
	decisions              []DecisionRecord
	noOpNominations        int
	latestByIncident       map[string]NominationRecord
	challengeByIncident    map[string]int
	commissionByIncident   map[string]int
	reconciledPairs        map[string]bool
}

func newFrontState() *frontState {
	return &frontState{
		deskID:               worldmachine.NewsroomFrontEntityID,
		seenNomination:       map[string]bool{},
		pendingSet:           map[string]bool{},
		nominationByID:       map[string]NominationRecord{},
		latestByIncident:     map[string]NominationRecord{},
		challengeByIncident:  map[string]int{},
		commissionByIncident: map[string]int{},
		reconciledPairs:      map[string]bool{},
	}
}
