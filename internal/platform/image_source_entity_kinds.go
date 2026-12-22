package platform

// The "instance of" (P31) values that let a name lookup's item stand for an
// organization or a place (image_source_entity.go). A name alone is weak
// evidence, so these are positive lists: an item with no P31, or with none of
// these (a novel, a film, a game, a painting, a taxon, a chemical, a surname),
// gets no picture. Only direct values are matched, with no subclass walk, so a
// rarer subclass ("village in <country>") is refused too: no picture is better
// than a wrong one. Add a value when a real entity is seen to be refused, and
// check its label on Wikidata first. Labels below were read from Wikidata on
// 2026-12-22.

var wikidataOrganizationKinds = map[string]bool{
	"Q43229":     true, // organization
	"Q163740":    true, // nonprofit organization
	"Q79913":     true, // non-governmental organization
	"Q1194093":   true, // international non-governmental organization
	"Q708676":    true, // charitable organization
	"Q157031":    true, // foundation
	"Q484652":    true, // international organization
	"Q245065":    true, // intergovernmental organization
	"Q15925165":  true, // specialized agency of the United Nations
	"Q139312011": true, // United Nations programmes and funds
	"Q15285626":  true, // organization established by the United Nations
	"Q4120211":   true, // regional organization
	"Q769802":    true, // continental union
	"Q1335818":   true, // supranational union
	"Q1127126":   true, // military alliance
	"Q1345691":   true, // international financial institution
	"Q5266746":   true, // development bank
	"Q327333":    true, // government agency
	"Q2659904":   true, // government organization
	"Q7188":      true, // government
	"Q35798":     true, // executive branch
	"Q910252":    true, // United States federal executive department
	"Q20857065":  true, // United States federal agency
	"Q20858006":  true, // federal law enforcement agency of the United States
	"Q1752939":   true, // independent agency of the United States government
	"Q68295960":  true, // Swedish government agency
	"Q74562105":  true, // government committee
	"Q1639780":   true, // regulatory agency
	"Q748720":    true, // institutions of the European Union
	"Q192350":    true, // ministry
	"Q1413677":   true, // justice ministry
	"Q20901295":  true, // foreign affairs ministry
	"Q4481741":   true, // federal ministry in Russia
	"Q732717":    true, // law enforcement agency
	"Q7574898":   true, // specialist law enforcement agency
	"Q182290":    true, // customs agency
	"Q47913":     true, // intelligence agency
	"Q125577386": true, // foreign intelligence service
	"Q17505024":  true, // space agency
	"Q1875618":   true, // aviation authority
	"Q11204":     true, // legislature
	"Q189445":    true, // bicameral legislature
	"Q37002670":  true, // unicameral legislature
	"Q35749":     true, // parliament
	"Q97374157":  true, // international parliament
	"Q41487":     true, // court
	"Q190752":    true, // supreme court
	"Q1262438":   true, // international court
	"Q4358176":   true, // council
	"Q66344":     true, // central bank
	"Q4830453":   true, // business
	"Q6881511":   true, // enterprise
	"Q783794":    true, // company
	"Q891723":    true, // public company
	"Q167037":    true, // corporation
	"Q270791":    true, // state-owned enterprise
	"Q1589009":   true, // privately held company
	"Q22687":     true, // bank
	"Q568041":    true, // universal bank
	"Q141145821": true, // global systemically important bank
	"Q786820":    true, // automobile manufacturer
	"Q936518":    true, // aerospace manufacturer
	"Q18388277":  true, // technology company
	"Q46970":     true, // airline
	"Q507619":    true, // retail chain
	"Q2990262":   true, // national oil company
	"Q18127":     true, // record label
	"Q2085381":   true, // publishing house
	"Q7278":      true, // political party
	"Q848197":    true, // parliamentary group
	"Q7210356":   true, // political organization
	"Q178790":    true, // labor union
	"Q2738074":   true, // political movement
	"Q772547":    true, // armed forces
	"Q37726":     true, // army
	"Q4508":      true, // navy
	"Q11218":     true, // United States Marine Corps
	"Q176799":    true, // military unit
	"Q15627509":  true, // military organization
	"Q17149090":  true, // armed organization
	"Q17127659":  true, // terrorist organization
	"Q138796":    true, // resistance movement
	"Q1057214":   true, // private military company
	"Q207320":    true, // paramilitary organization
	"Q3918":      true, // university
	"Q875538":    true, // public university
	"Q902104":    true, // private university
	"Q15936437":  true, // research university
	"Q31855":     true, // research institute
	"Q155271":    true, // think tank
	"Q16917":     true, // hospital
	"Q847017":    true, // sports club
	"Q12973014":  true, // sports team
	"Q476028":    true, // association football club
	"Q15944511":  true, // association football team
	"Q13393265":  true, // basketball team
	"Q4498974":   true, // ice hockey team
	"Q13027888":  true, // baseball team
	"Q623109":    true, // sports league
	"Q15991290":  true, // professional sports league
	"Q18536323":  true, // basketball league
	"Q192283":    true, // news agency
	"Q11032":     true, // newspaper
	"Q1110794":   true, // daily newspaper
	"Q15265344":  true, // broadcaster
	"Q1126006":   true, // public broadcaster
	"Q1254874":   true, // television network
	"Q1616075":   true, // television station
}

var wikidataPlaceKinds = map[string]bool{
	"Q6256":      true, // country
	"Q3624078":   true, // sovereign state
	"Q10711424":  true, // state with limited recognition
	"Q3336843":   true, // constituent country of the United Kingdom
	"Q112099":    true, // island country
	"Q133442":    true, // city-state
	"Q3024240":   true, // historical country
	"Q1620908":   true, // historical region
	"Q56061":     true, // administrative territorial entity
	"Q1048835":   true, // political territorial entity
	"Q10864048":  true, // first-level administrative division
	"Q13220204":  true, // second-level administrative division
	"Q35657":     true, // U.S. state
	"Q107390":    true, // federated state
	"Q1221156":   true, // federated state of Germany
	"Q11828004":  true, // province of Canada
	"Q3348196":   true, // oblast of Ukraine
	"Q24698":     true, // region of the Philippines
	"Q5852411":   true, // state of Australia
	"Q1496967":   true, // territory
	"Q161243":    true, // dependent territory
	"Q783733":    true, // unincorporated territory of the United States
	"Q1352230":   true, // territory of the United States
	"Q779415":    true, // special administrative region of China
	"Q788176":    true, // autonomous administrative territorial entity
	"Q66724388":  true, // autonomous country within the Kingdom of Denmark
	"Q15239622":  true, // disputed territory
	"Q2577883":   true, // occupied territory
	"Q45220060":  true, // Region of Palestine
	"Q5284036":   true, // divided region
	"Q486972":    true, // human settlement
	"Q515":       true, // city
	"Q1549591":   true, // big city
	"Q200250":    true, // metropolis
	"Q174844":    true, // megacity
	"Q208511":    true, // global city
	"Q5119":      true, // capital city
	"Q7930989":   true, // city or town
	"Q3957":      true, // town
	"Q532":       true, // village
	"Q15284":     true, // municipality
	"Q2264924":   true, // port city
	"Q902814":    true, // border city
	"Q15661340":  true, // ancient city
	"Q1093829":   true, // city in the United States
	"Q15063611":  true, // city in the state of New York
	"Q62049":     true, // county seat
	"Q3301053":   true, // consolidated city-county
	"Q408804":    true, // borough of New York City
	"Q12131624":  true, // city in Ukraine
	"Q484170":    true, // commune of France
	"Q747074":    true, // comune of Italy
	"Q262166":    true, // municipality in Germany
	"Q2039348":   true, // municipality of the Netherlands
	"Q3327873":   true, // local municipality of Quebec
	"Q123705":    true, // neighborhood
	"Q188509":    true, // suburb
	"Q702492":    true, // urban area
	"Q15243209":  true, // historic district
	"Q82794":     true, // region
	"Q2221906":   true, // geographic location
	"Q5107":      true, // continent
	"Q2418896":   true, // part of the world
	"Q3502482":   true, // cultural region
	"Q137186904": true, // transcontinental region
	"Q7631958":   true, // subregion
	"Q9430":      true, // ocean
	"Q165":       true, // sea
	"Q1973404":   true, // adjacent sea
	"Q37901":     true, // strait
	"Q4022":      true, // river
	"Q23397":     true, // lake
	"Q39594":     true, // bay
	"Q93352":     true, // coast
	"Q23442":     true, // island
	"Q34763":     true, // peninsula
	"Q8502":      true, // mountain
	"Q46831":     true, // mountain range
	"Q8072":      true, // volcano
	"Q75520":     true, // plateau
	"Q39816":     true, // valley
	"Q133056":    true, // mountain pass
	"Q8514":      true, // desert
	"Q4421":      true, // forest
	"Q12284":     true, // canal
	"Q949819":    true, // ship canal
	"Q12280":     true, // bridge
	"Q12323":     true, // dam
	"Q159719":    true, // power station
	"Q1248784":   true, // airport
	"Q644371":    true, // international airport
	"Q94993988":  true, // commercial traffic aerodrome
	"Q62447":     true, // aerodrome
	"Q695850":    true, // airbase
	"Q44782":     true, // port
	"Q15310171":  true, // seaport
	"Q245016":    true, // military base
	"Q18691599":  true, // military installation
	"Q41176":     true, // building
	"Q811979":    true, // built structure
	"Q16831714":  true, // government building
	"Q52177058":  true, // civic building
	"Q1802963":   true, // mansion
	"Q2114972":   true, // presidential palace
	"Q481289":    true, // official residence
	"Q16560":     true, // palace
	"Q2319498":   true, // architectural landmark
	"Q1440476":   true, // lattice tower
	"Q1440300":   true, // observation tower
	"Q4989906":   true, // monument
	"Q839954":    true, // archaeological site
	"Q483110":    true, // stadium
	"Q1076486":   true, // sports venue
	"Q32815":     true, // mosque
	"Q44613":     true, // monastery
	"Q34627":     true, // synagogue
	"Q2977":      true, // cathedral
	"Q16970":     true, // church building
	"Q39715":     true, // lighthouse
	"Q22698":     true, // park
	"Q174782":    true, // square
	"Q79007":     true, // street
}
