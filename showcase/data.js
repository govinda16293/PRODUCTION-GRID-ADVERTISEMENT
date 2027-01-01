// Made-up data from api/cmd/demoseed, and the click model that ml/train.py learned from it.
const DATA = {
 "views": 23153,
 "clicks": 1246,
 "free": 119,
 "spent": 1094194,
 "owners": 765379,
 "days": [
  [
   1,
   55360
  ],
  [
   2,
   61381
  ],
  [
   3,
   82071
  ],
  [
   4,
   67454
  ],
  [
   5,
   69058
  ],
  [
   6,
   74436
  ],
  [
   7,
   80417
  ],
  [
   8,
   71787
  ],
  [
   9,
   81143
  ],
  [
   10,
   94467
  ],
  [
   11,
   87518
  ],
  [
   12,
   97989
  ],
  [
   13,
   79409
  ],
  [
   14,
   91704
  ]
 ],
 "ads": [
  [
   "Chai Baksa",
   11997,
   757,
   485158
  ],
  [
   "Gully Kicks",
   626,
   26,
   37792
  ],
  [
   "Khel Ghar",
   3864,
   241,
   271723
  ],
  [
   "Mitti Diya",
   2258,
   122,
   99580
  ],
  [
   "Pustak Adda",
   878,
   24,
   14142
  ],
  [
   "Safar Bags",
   3530,
   76,
   185799
  ]
 ],
 "lift": [
  {
   "shop": "Chai Baksa",
   "shown": 3384,
   "shownBought": 259,
   "held": 861,
   "heldBought": 27,
   "spent": 482353
  },
  {
   "shop": "Safar Bags",
   "shown": 1978,
   "shownBought": 54,
   "held": 530,
   "heldBought": 18,
   "spent": 164868
  }
 ],
 "adverts": [
  {
   "id": "bdb9aede-0521-52b3-be3d-e72a4b56372c",
   "shop": "Chai Baksa",
   "title": "Assam chai, first box ₹99",
   "body": "Fresh from the garden. Free delivery on your first order.",
   "bid": 900,
   "include": [],
   "exclude": [],
   "reward": "Free masala tin with your first box",
   "code": "",
   "cap": 3
  },
  {
   "id": "1d0f9ac9-2063-5548-8a30-5247c61916ec",
   "shop": "Gully Kicks",
   "title": "Sneakers under ₹1,999",
   "body": "New drops every Friday. Easy size exchange.",
   "bid": 1600,
   "include": [],
   "exclude": [
    "[?&]cat=(kitchen|garden)(&|$)"
   ],
   "reward": "",
   "code": "",
   "cap": 3
  },
  {
   "id": "64d8ab52-0dab-5fc2-8ba8-bdfba36b936e",
   "shop": "Khel Ghar",
   "title": "Cricket bats from ₹1,499",
   "body": "English and Kashmir willow, knocked in and ready to play.",
   "bid": 1400,
   "include": [
    "[?&]cat=(sports|books|mobile)(&|$)"
   ],
   "exclude": [],
   "reward": "₹150 off any bat",
   "code": "BALLA150",
   "cap": 3
  },
  {
   "id": "9afa4770-34d8-53ab-8ef8-f6e3dde965f7",
   "shop": "Mitti Diya",
   "title": "Hand-poured candles, ₹249",
   "body": "Made by a women's collective in Jaipur.",
   "bid": 1000,
   "include": [
    "[?&]cat=(garden|kitchen|fashion)(&|$)"
   ],
   "exclude": [],
   "reward": "",
   "code": "",
   "cap": 3
  },
  {
   "id": "60f39dc2-bdea-58e0-be1f-5223978b94b2",
   "shop": "Pustak Adda",
   "title": "Buy 2 books, get 1 free",
   "body": "Hindi, English and Punjabi titles, sent the same day.",
   "bid": 700,
   "include": [],
   "exclude": [],
   "reward": "",
   "code": "",
   "cap": 3
  },
  {
   "id": "c9b715d9-fb09-5017-be3d-8a66c65712bb",
   "shop": "Safar Bags",
   "title": "Cabin bags with a 5 year warranty",
   "body": "Light, tough and made to fit the overhead bin.",
   "bid": 3000,
   "include": [
    "[?&]amount=\\d{4,}"
   ],
   "exclude": [],
   "reward": "",
   "code": "",
   "cap": 3
  }
 ],
 "websites": [
  {
   "slot": "15a1de3e-2087-589a-a615-ca262a4b2c5e",
   "name": "Harit Plants",
   "domain": "harit-plants.example",
   "block": [],
   "cat": "garden",
   "item": "Areca palm, 2 feet",
   "amount": 549
  },
  {
   "slot": "126daeb0-7ce7-58e0-8e82-803cefb57b95",
   "name": "Phone Wala",
   "domain": "phone-wala.example",
   "block": [
    "phones?|mobiles?"
   ],
   "cat": "mobile",
   "item": "Tempered glass and case",
   "amount": 649
  },
  {
   "slot": "e8ca7a1e-2017-5e63-987e-8dba23f86688",
   "name": "Rasoi Steel",
   "domain": "rasoi-steel.example",
   "block": [
    "warranty"
   ],
   "cat": "kitchen",
   "item": "Pressure cooker, 5 litre",
   "amount": 2150
  },
  {
   "slot": "1f22723c-e0d6-562d-904c-5e2b48960f2e",
   "name": "Suti Kurta",
   "domain": "suti-kurta.example",
   "block": [
    "sneakers?|kurtas?"
   ],
   "cat": "fashion",
   "item": "Indigo cotton kurta",
   "amount": 1299
  }
 ]
};
const MODEL = {"version":2,"intercept":-3.46256,"weights":{"bought=126daeb0-7ce7-58e0-8e82-803cefb57b95>1d0f9ac9-2063-5548-8a30-5247c61916ec":0.20431,"bought=126daeb0-7ce7-58e0-8e82-803cefb57b95>60f39dc2-bdea-58e0-be1f-5223978b94b2":-0.00815,"bought=126daeb0-7ce7-58e0-8e82-803cefb57b95>64d8ab52-0dab-5fc2-8ba8-bdfba36b936e":0.24085,"bought=126daeb0-7ce7-58e0-8e82-803cefb57b95>9afa4770-34d8-53ab-8ef8-f6e3dde965f7":-0.43479,"bought=126daeb0-7ce7-58e0-8e82-803cefb57b95>bdb9aede-0521-52b3-be3d-e72a4b56372c":-0.18749,"bought=126daeb0-7ce7-58e0-8e82-803cefb57b95>c9b715d9-fb09-5017-be3d-8a66c65712bb":-0.22361,"bought=15a1de3e-2087-589a-a615-ca262a4b2c5e>1d0f9ac9-2063-5548-8a30-5247c61916ec":-0.23151,"bought=15a1de3e-2087-589a-a615-ca262a4b2c5e>60f39dc2-bdea-58e0-be1f-5223978b94b2":-0.24203,"bought=15a1de3e-2087-589a-a615-ca262a4b2c5e>64d8ab52-0dab-5fc2-8ba8-bdfba36b936e":-0.49224,"bought=15a1de3e-2087-589a-a615-ca262a4b2c5e>9afa4770-34d8-53ab-8ef8-f6e3dde965f7":0.21766,"bought=15a1de3e-2087-589a-a615-ca262a4b2c5e>bdb9aede-0521-52b3-be3d-e72a4b56372c":0.18742,"bought=15a1de3e-2087-589a-a615-ca262a4b2c5e>c9b715d9-fb09-5017-be3d-8a66c65712bb":-0.2112,"bought=1f22723c-e0d6-562d-904c-5e2b48960f2e>1d0f9ac9-2063-5548-8a30-5247c61916ec":-0.19268,"bought=1f22723c-e0d6-562d-904c-5e2b48960f2e>60f39dc2-bdea-58e0-be1f-5223978b94b2":0.02218,"bought=1f22723c-e0d6-562d-904c-5e2b48960f2e>64d8ab52-0dab-5fc2-8ba8-bdfba36b936e":-0.08542,"bought=1f22723c-e0d6-562d-904c-5e2b48960f2e>9afa4770-34d8-53ab-8ef8-f6e3dde965f7":-0.02652,"bought=1f22723c-e0d6-562d-904c-5e2b48960f2e>bdb9aede-0521-52b3-be3d-e72a4b56372c":-0.06637,"bought=1f22723c-e0d6-562d-904c-5e2b48960f2e>c9b715d9-fb09-5017-be3d-8a66c65712bb":0.39046,"bought=e8ca7a1e-2017-5e63-987e-8dba23f86688>1d0f9ac9-2063-5548-8a30-5247c61916ec":-0.03403,"bought=e8ca7a1e-2017-5e63-987e-8dba23f86688>60f39dc2-bdea-58e0-be1f-5223978b94b2":-0.12433,"bought=e8ca7a1e-2017-5e63-987e-8dba23f86688>64d8ab52-0dab-5fc2-8ba8-bdfba36b936e":-0.30859,"bought=e8ca7a1e-2017-5e63-987e-8dba23f86688>9afa4770-34d8-53ab-8ef8-f6e3dde965f7":0.41354,"bought=e8ca7a1e-2017-5e63-987e-8dba23f86688>bdb9aede-0521-52b3-be3d-e72a4b56372c":0.20321,"bought=e8ca7a1e-2017-5e63-987e-8dba23f86688>c9b715d9-fb09-5017-be3d-8a66c65712bb":-0.35012,"campaign=1d0f9ac9-2063-5548-8a30-5247c61916ec":0.01412,"campaign=60f39dc2-bdea-58e0-be1f-5223978b94b2":-0.27768,"campaign=64d8ab52-0dab-5fc2-8ba8-bdfba36b936e":0.20509,"campaign=9afa4770-34d8-53ab-8ef8-f6e3dde965f7":0.01551,"campaign=bdb9aede-0521-52b3-be3d-e72a4b56372c":0.32326,"campaign=c9b715d9-fb09-5017-be3d-8a66c65712bb":-0.42174,"clicked=64d8ab52-0dab-5fc2-8ba8-bdfba36b936e>64d8ab52-0dab-5fc2-8ba8-bdfba36b936e":0.14147,"clicked=64d8ab52-0dab-5fc2-8ba8-bdfba36b936e>bdb9aede-0521-52b3-be3d-e72a4b56372c":0.16914,"clicked=64d8ab52-0dab-5fc2-8ba8-bdfba36b936e>c9b715d9-fb09-5017-be3d-8a66c65712bb":-0.04348,"clicked=9afa4770-34d8-53ab-8ef8-f6e3dde965f7>60f39dc2-bdea-58e0-be1f-5223978b94b2":-0.08357,"clicked=9afa4770-34d8-53ab-8ef8-f6e3dde965f7>9afa4770-34d8-53ab-8ef8-f6e3dde965f7":-0.07648,"clicked=9afa4770-34d8-53ab-8ef8-f6e3dde965f7>bdb9aede-0521-52b3-be3d-e72a4b56372c":-0.09249,"clicked=9afa4770-34d8-53ab-8ef8-f6e3dde965f7>c9b715d9-fb09-5017-be3d-8a66c65712bb":-0.08147,"clicked=bdb9aede-0521-52b3-be3d-e72a4b56372c>1d0f9ac9-2063-5548-8a30-5247c61916ec":-0.00343,"clicked=bdb9aede-0521-52b3-be3d-e72a4b56372c>60f39dc2-bdea-58e0-be1f-5223978b94b2":-0.06366,"clicked=bdb9aede-0521-52b3-be3d-e72a4b56372c>64d8ab52-0dab-5fc2-8ba8-bdfba36b936e":-0.37532,"clicked=bdb9aede-0521-52b3-be3d-e72a4b56372c>9afa4770-34d8-53ab-8ef8-f6e3dde965f7":-0.10549,"clicked=bdb9aede-0521-52b3-be3d-e72a4b56372c>bdb9aede-0521-52b3-be3d-e72a4b56372c":0.0984,"clicked=bdb9aede-0521-52b3-be3d-e72a4b56372c>c9b715d9-fb09-5017-be3d-8a66c65712bb":-0.22172,"clicked=c9b715d9-fb09-5017-be3d-8a66c65712bb>64d8ab52-0dab-5fc2-8ba8-bdfba36b936e":0.08015,"clicked=c9b715d9-fb09-5017-be3d-8a66c65712bb>bdb9aede-0521-52b3-be3d-e72a4b56372c":-0.14451,"clicked=c9b715d9-fb09-5017-be3d-8a66c65712bb>c9b715d9-fb09-5017-be3d-8a66c65712bb":-0.02576,"device=desktop":-0.63286,"device=mobile":0.49142,"here=126daeb0-7ce7-58e0-8e82-803cefb57b95>1d0f9ac9-2063-5548-8a30-5247c61916ec":0.01412,"here=126daeb0-7ce7-58e0-8e82-803cefb57b95>60f39dc2-bdea-58e0-be1f-5223978b94b2":-0.07038,"here=126daeb0-7ce7-58e0-8e82-803cefb57b95>64d8ab52-0dab-5fc2-8ba8-bdfba36b936e":0.20509,"here=126daeb0-7ce7-58e0-8e82-803cefb57b95>bdb9aede-0521-52b3-be3d-e72a4b56372c":-0.03059,"here=126daeb0-7ce7-58e0-8e82-803cefb57b95>c9b715d9-fb09-5017-be3d-8a66c65712bb":-0.19439,"here=15a1de3e-2087-589a-a615-ca262a4b2c5e>60f39dc2-bdea-58e0-be1f-5223978b94b2":0.07107,"here=15a1de3e-2087-589a-a615-ca262a4b2c5e>9afa4770-34d8-53ab-8ef8-f6e3dde965f7":0.05013,"here=15a1de3e-2087-589a-a615-ca262a4b2c5e>bdb9aede-0521-52b3-be3d-e72a4b56372c":0.24451,"here=15a1de3e-2087-589a-a615-ca262a4b2c5e>c9b715d9-fb09-5017-be3d-8a66c65712bb":-0.44046,"here=1f22723c-e0d6-562d-904c-5e2b48960f2e>60f39dc2-bdea-58e0-be1f-5223978b94b2":-0.15669,"here=1f22723c-e0d6-562d-904c-5e2b48960f2e>9afa4770-34d8-53ab-8ef8-f6e3dde965f7":-0.17034,"here=1f22723c-e0d6-562d-904c-5e2b48960f2e>bdb9aede-0521-52b3-be3d-e72a4b56372c":-0.0331,"here=1f22723c-e0d6-562d-904c-5e2b48960f2e>c9b715d9-fb09-5017-be3d-8a66c65712bb":0.21311,"here=e8ca7a1e-2017-5e63-987e-8dba23f86688>60f39dc2-bdea-58e0-be1f-5223978b94b2":-0.12169,"here=e8ca7a1e-2017-5e63-987e-8dba23f86688>9afa4770-34d8-53ab-8ef8-f6e3dde965f7":0.13573,"here=e8ca7a1e-2017-5e63-987e-8dba23f86688>bdb9aede-0521-52b3-be3d-e72a4b56372c":0.14243,"hour=0":-0.14973,"hour=1":-0.21179,"hour=10":0.13017,"hour=11":-0.05819,"hour=12":0.0028,"hour=13":-0.04293,"hour=14":-0.04442,"hour=15":-0.15989,"hour=16":-0.02806,"hour=17":0.03398,"hour=18":0.02706,"hour=19":0.1827,"hour=2":-0.10381,"hour=20":0.04677,"hour=21":-0.03889,"hour=22":-0.09184,"hour=23":0.06785,"hour=3":0.2037,"hour=4":0.09701,"hour=5":0.09188,"hour=6":-0.20833,"hour=7":-0.2154,"hour=8":0.22672,"hour=9":0.1012,"passed=1d0f9ac9-2063-5548-8a30-5247c61916ec":0.13317,"passed=60f39dc2-bdea-58e0-be1f-5223978b94b2":0.14628,"passed=64d8ab52-0dab-5fc2-8ba8-bdfba36b936e":0.17648,"passed=9afa4770-34d8-53ab-8ef8-f6e3dde965f7":0.08056,"passed=bdb9aede-0521-52b3-be3d-e72a4b56372c":-0.02151,"passed=c9b715d9-fb09-5017-be3d-8a66c65712bb":-0.0903,"slot=126daeb0-7ce7-58e0-8e82-803cefb57b95":-0.07615,"slot=15a1de3e-2087-589a-a615-ca262a4b2c5e":-0.07475,"slot=1f22723c-e0d6-562d-904c-5e2b48960f2e":-0.14701,"slot=e8ca7a1e-2017-5e63-987e-8dba23f86688":0.15648}};
if (typeof module !== "undefined") module.exports = { DATA, MODEL };
