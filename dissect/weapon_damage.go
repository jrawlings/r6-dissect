package dissect

// bodyDamage is the HP one bullet takes off with a body hit at close range, per weapon (asset ID,
// as in Loadout), read from the archive's healthEvents in Y11S4: the most common drop when a
// shooter holding the weapon hit someone without downing them. Limb hits take about 0.75 of it,
// and drops of about 1.1 of it are common too. Shotguns that fire pellets are left out: one
// blast is one shot whatever number of pellets land.
var bodyDamage = map[uint64]int{
	1366019208:   38, // 416-C Carbine
	1366019292:   69, // 417
	1366019328:   43, // 552 Commando
	1366019340:   47, // 556xi
	1366019364:   46, // 6P41
	13333481354:  36, // 9mm C1
	1366019652:   34, // 9x19VSN
	55586802095:  69, // ACS12
	1366019220:   40, // AK-12
	161289761740: 44, // AK-74M
	127174503954: 35, // ALDA 5.56
	139558931653: 59, // AR-15.50
	1366019268:   41, // AR33
	161289761758: 47, // ARX200
	1366019232:   42, // AUG A2
	78526932169:  35, // C75 Auto
	39149216458:  42, // C7E
	13333481726:  40, // C8-SFW
	168013421941: 38, // Commando 9
	34160268720:  71, // D-50
	282404990418: 60, // DP27
	1366019244:   37, // F2
	168013421923: 38, // F90
	1366019988:   34, // FMG-9
	1366019256:   38, // G36C
	1366019352:   37, // G8A1
	78526932247:  36, // K1A
	1366019304:   47, // L85A2
	38581443712:  42, // M12
	139558931671: 44, // M4
	68967567352:  45, // M762
	449922733130: 33, // MBZ-19
	78526932091:  56, // Mk 14 EBR
	10929932395:  44, // Mk17 CQB
	1366019604:   27, // MP5
	1366019592:   30, // MP5K
	1366019616:   32, // MP7
	34160268747:  26, // MPX
	127174504008: 26, // Mx4 Storm
	1366019496:   44, // P12
	1366019472:   45, // P9
	1366019628:   22, // P90
	38581443640:  47, // PARA-308
	409707105529: 36, // PCX-33
	44316587837:  34, // PDW9
	431308949290: 62, // PMR90A2
	385168104894: 37, // POF9
	1366019316:   39, // R4-C
	291191166795: 45, // SC3000K
	68967567508:  23, // Scorpion EVO 3 A1
	1366019400:   32, // SMG-11
	78526932130:  16, // SMG-12
	55586802503:  42, // Spear .308
	139558932060: 35, // SPSMG9
	53995319912:  28, // T-5 SMG
	53995319813:  46, // T-95 LSW
	161289761794: 75, // TCSG12
	39149214704:  40, // Type-89
	1366019640:   42, // UMP45
	372271879863: 36, // UZK50GI
	55586802030:  44, // V308
	44316587819:  23, // Vector .45 ACP
	437464101745: 49, // XK23
}
